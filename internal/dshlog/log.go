// Package dshlog reads native DeepSeek Harness v4 session logs without modifying
// their source files. Its transcript view is observational, not model replay.
package dshlog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	maxCompressed = 64 << 20
	maxExpanded   = 128 << 20
	maxLine       = 8 << 20
	maxEvents     = 100000
)

// Header is the immutable native session metadata; all times are Unix milliseconds.
type Header struct {
	Type            string `json:"type"`
	Version         int    `json:"version"`
	ID              string `json:"id"`
	CreatedAt       int64  `json:"createdAt"`
	Cwd             string `json:"cwd"`
	IsSeeded        bool   `json:"isSeeded"`
	ParentSession   string `json:"parentSession"`
	Origin          string `json:"origin"`
	DelegationDepth int    `json:"delegationDepth"`
}

// Event preserves plugin-extensible event data and surface replacement metadata.
type Event struct {
	Type      string          `json:"type"`
	Seq       int64           `json:"seq"`
	Time      int64           `json:"time"`
	Data      json.RawMessage `json:"data"`
	SurfaceOp json.RawMessage `json:"surfaceOp"`
}

// Log contains a bounded snapshot of validated records. Incomplete identifies a
// recoverable append tail, never an invalid checksum or malformed complete row.
type Log struct {
	Header     Header
	Events     []Event
	Incomplete bool
}

// Message is visible human conversation text, excluding reasoning and tools.
type Message struct {
	Role string
	Text string
	Time time.Time
	Seq  int64
}

// Read accepts plaintext JSONL and concatenated Zstandard frames. It snapshots
// the file length before reading so an active writer cannot extend the read.
func Read(ctx context.Context, path string) (*Log, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("DSH session log is not a regular file")
	}
	raw := bufio.NewReader(&contextReader{ctx: ctx, reader: io.NewSectionReader(f, 0, info.Size())})
	magic, _ := raw.Peek(4)
	compressed := strings.HasSuffix(path, ".zstd") || bytes.Equal(magic, []byte{0x28, 0xb5, 0x2f, 0xfd})
	limit := int64(maxExpanded)
	if compressed {
		limit = maxCompressed
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("DSH session log exceeds %d-byte source limit", limit)
	}
	var input io.Reader = raw
	if compressed {
		decoder, decErr := zstd.NewReader(raw, zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(maxExpanded),
			zstd.WithDecoderMaxWindow(maxExpanded))
		if decErr != nil {
			return nil, fmt.Errorf("DSH zstd decoder: %w", decErr)
		}
		defer decoder.Close()
		input = decoder
	}
	return readRecords(ctx, input, maxExpanded, maxLine, maxEvents)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// readRecords exposes limits internally so tests can exercise every boundary
// without allocating hundreds of megabytes.
func readRecords(ctx context.Context, input io.Reader, expandedLimit, lineLimit, eventLimit int) (*Log, error) {
	r := bufio.NewReaderSize(&contextReader{ctx: ctx,
		reader: io.LimitReader(input, int64(expandedLimit)+1)}, 64<<10)
	log := &Log{}
	var line []byte
	var total, rows int
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		part, err := r.ReadSlice('\n')
		total += len(part)
		if total > expandedLimit {
			return nil, errors.New("DSH session exceeds expanded-byte limit")
		}
		if len(line)+len(part) > lineLimit {
			return nil, errors.New("DSH session record exceeds line-byte limit")
		}
		line = append(line, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		tail := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !tail {
			return nil, fmt.Errorf("DSH session decode: %w", err)
		}
		if len(line) > 0 {
			complete := line[len(line)-1] == '\n'
			if !json.Valid(line) {
				var value any
				jsonErr := json.Unmarshal(line, &value)
				if !complete && tail && jsonErr != nil && jsonErr.Error() == "unexpected end of JSON input" {
					log.Incomplete = true
				} else {
					return nil, fmt.Errorf("DSH session row %d is invalid JSON", rows+1)
				}
			} else if rows == 0 {
				if decodeErr := decodeHeader(line, &log.Header); decodeErr != nil {
					return nil, decodeErr
				}
				rows++
			} else {
				if len(log.Events) >= eventLimit {
					return nil, errors.New("DSH session exceeds event-count limit")
				}
				event, decodeErr := decodeEvent(line, int64(len(log.Events)))
				if decodeErr != nil {
					return nil, decodeErr
				}
				log.Events = append(log.Events, event)
				rows++
			}
		}
		line = line[:0]
		if tail {
			if cancelErr := ctx.Err(); cancelErr != nil {
				return nil, cancelErr
			}
			log.Incomplete = log.Incomplete || errors.Is(err, io.ErrUnexpectedEOF)
			break
		}
	}
	if rows == 0 {
		return nil, errors.New("DSH session has no complete header")
	}
	if log.Header.IsSeeded && log.inheritedCut() < 0 && !log.Incomplete {
		return nil, errors.New("DSH seeded session has no inherited boundary")
	}
	return log, nil
}

func decodeHeader(line []byte, header *Header) error {
	var wire struct {
		Header
		CreatedAt       *int64 `json:"createdAt"`
		IsSeeded        *bool  `json:"isSeeded"`
		DelegationDepth *int   `json:"delegationDepth"`
	}
	if err := json.Unmarshal(line, &wire); err != nil {
		return fmt.Errorf("DSH session header: %w", err)
	}
	*header = wire.Header
	if header.Type != "session" || header.Version != 4 {
		return fmt.Errorf("unsupported DSH session header type %q version %d (expected session v4)", header.Type, header.Version)
	}
	if header.ID == "" || wire.CreatedAt == nil || *wire.CreatedAt < 0 ||
		wire.IsSeeded == nil || wire.DelegationDepth == nil || *wire.DelegationDepth < 0 {
		return errors.New("invalid DSH session header metadata")
	}
	header.CreatedAt, header.IsSeeded, header.DelegationDepth = *wire.CreatedAt, *wire.IsSeeded, *wire.DelegationDepth
	return nil
}

func decodeEvent(line []byte, expected int64) (Event, error) {
	var wire struct {
		Event
		Seq  *int64 `json:"seq"`
		Time *int64 `json:"time"`
	}
	if err := json.Unmarshal(line, &wire); err != nil {
		return Event{}, fmt.Errorf("DSH event %d: %w", expected, err)
	}
	if wire.Seq == nil || *wire.Seq != expected {
		return Event{}, fmt.Errorf("DSH event sequence is not contiguous at %d", expected)
	}
	if wire.Time == nil || *wire.Time < 0 || wire.Type == "" || len(wire.Data) == 0 {
		return Event{}, fmt.Errorf("invalid DSH event envelope at %d", expected)
	}
	wire.Event.Seq, wire.Event.Time = *wire.Seq, *wire.Time
	return wire.Event, nil
}

func (l *Log) inheritedCut() int {
	cut := -1
	for i, event := range l.Events {
		if event.Type != "session/end-seed" {
			continue
		}
		var data struct {
			Inherited bool `json:"inherited"`
		}
		if json.Unmarshal(event.Data, &data) == nil && data.Inherited {
			cut = i
		}
	}
	return cut
}

// OwnEvents excludes every inherited ancestor event in seeded sessions.
func (l *Log) OwnEvents() []Event {
	if !l.Header.IsSeeded {
		return l.Events
	}
	cut := l.inheritedCut()
	if cut < 0 {
		return nil // A growing fork has not committed its lineage boundary yet.
	}
	return l.Events[cut+1:]
}

// Messages keeps the original append-origin human conversation even when model
// context has been compacted. It never indexes replacement copies or streams.
func (l *Log) Messages() []Message {
	var messages []Message
	for _, event := range l.OwnEvents() {
		var operation string
		if json.Unmarshal(event.SurfaceOp, &operation) != nil || operation != "append" {
			continue
		}
		var data struct {
			Content json.RawMessage `json:"content"`
			Source  struct {
				Kind string `json:"kind"`
			} `json:"source"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(event.Data, &data) != nil {
			continue
		}
		var role, text string
		switch event.Type {
		case "user/message":
			if data.Source.Kind != "user" {
				continue
			}
			role, text = "user", Text(data.Content)
		case "assistant/message":
			role, text = "assistant", Text(data.Message.Content)
		default:
			continue
		}
		text = strings.TrimSpace(text)
		if text != "" {
			messages = append(messages, Message{Role: role, Text: text,
				Time: time.UnixMilli(event.Time), Seq: event.Seq})
		}
	}
	return messages
}

// Text extracts only text blocks. Images, reasoning and tool arguments/results
// must never become searchable text through implicit JSON serialization.
func Text(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			texts = append(texts, block.Text)
		}
	}
	return strings.Join(texts, "\n")
}
