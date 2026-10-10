package dshlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

const testHeader = `{"type":"session","version":4,"id":"test-session","createdAt":1780000000000,"cwd":"/work","isSeeded":false,"delegationDepth":0}` + "\n"

func row(seq int, kind, data string) string {
	return fmt.Sprintf(`{"type":%q,"seq":%d,"time":1780000000010,"surfaceOp":"append","data":%s}`+"\n", kind, seq, data)
}

func frame(t *testing.T, data string) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(true), zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	return enc.EncodeAll([]byte(data), nil)
}

func file(t *testing.T, suffix string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.v4.jsonl"+suffix)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadPlainAndConcatenatedFrames(t *testing.T) {
	first := row(0, "user/message", `{"source":{"kind":"user"},"content":[{"type":"text","text":"hello"}]}`)
	second := row(1, "assistant/message", `{"message":{"content":[{"type":"text","text":"world"}]}}`)
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprint(compressed), func(t *testing.T) {
			data := []byte(testHeader + first + second)
			suffix := ""
			if compressed {
				suffix = ".zstd"
				data = append(frame(t, testHeader+first), frame(t, second)...)
			}
			path := file(t, suffix, data)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			log, err := Read(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			if log.Incomplete || log.Header.ID != "test-session" || len(log.Events) != 2 {
				t.Fatalf("unexpected log metadata: %#v", log.Header)
			}
			messages := log.Messages()
			if len(messages) != 2 || messages[0].Role != "user" || messages[0].Text != "hello" || messages[1].Text != "world" {
				t.Fatalf("unexpected messages: %#v", messages)
			}
			if messages[1].Time != time.UnixMilli(1780000000010) || messages[1].Seq != 1 {
				t.Fatal("message provenance lost")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, after) {
				t.Fatal("source file was modified")
			}
			info, err := os.Stat(path)
			if err != nil || !info.ModTime().Equal(before.ModTime()) {
				t.Fatal("source modification time changed")
			}
		})
	}
}

func TestReadTornAppendTails(t *testing.T) {
	complete := testHeader + row(0, "turn/start", `{"turn":0}`)
	next := frame(t, row(1, "turn/end", `{"turn":0,"reason":"completed"}`))
	tests := []struct {
		name, suffix string
		data         []byte
	}{
		{"json", "", []byte(complete + `{"type":"turn/end","seq":1`)},
		{"compressed-json", ".zstd", frame(t, complete+`{"type":"turn/end","seq":1`)},
		{"frame-magic", ".zstd", append(frame(t, complete), next[:3]...)},
		{"frame-header", ".zstd", append(frame(t, complete), next[:7]...)},
		{"frame-body", ".zstd", append(frame(t, complete), next[:len(next)/2]...)},
		{"checksum", ".zstd", append(frame(t, complete), next[:len(next)-2]...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, err := Read(context.Background(), file(t, tt.suffix, tt.data))
			if err != nil {
				t.Fatal(err)
			}
			if !log.Incomplete || len(log.Events) < 1 || log.Events[0].Seq != 0 {
				t.Fatalf("validated prefix not retained: %#v", log)
			}
		})
	}
}

func TestReadRejectsCorruptCompleteRecords(t *testing.T) {
	valid := testHeader + row(0, "turn/start", `{"turn":0}`)
	badCRC := frame(t, valid)
	badCRC[len(badCRC)-1] ^= 1
	for _, tt := range []struct {
		name, suffix string
		data         []byte
	}{
		{"checksum", ".zstd", badCRC},
		{"checksum-before-torn-tail", ".zstd", append(badCRC, 0x28, 0xb5)},
		{"malformed-complete-json", "", []byte(valid + "{\n")},
		{"malformed-final-json", "", []byte(valid + `{broken`)},
		{"missing-sequence", "", []byte(testHeader + `{"type":"turn/start","time":1,"data":{}}` + "\n")},
		{"jumped-sequence", "", []byte(testHeader + row(2, "turn/start", `{}`))},
		{"repeated-sequence", "", []byte(valid + row(0, "turn/end", `{}`))},
		{"fractional-sequence", "", []byte(testHeader + `{"type":"turn/start","seq":0.5,"time":1,"data":{}}` + "\n")},
		{"future-version", "", []byte(strings.Replace(testHeader, `"version":4`, `"version":5`, 1))},
		{"legacy-version", "", []byte(strings.Replace(testHeader, `"version":4`, `"version":3`, 1))},
		{"wrong-header-type", "", []byte(strings.Replace(testHeader, `"type":"session"`, `"type":"config"`, 1))},
		{"missing-header-created-at", "", []byte(strings.Replace(testHeader, `"createdAt":1780000000000,`, "", 1))},
		{"missing-header-seeded", "", []byte(strings.Replace(testHeader, `"isSeeded":false,`, "", 1))},
		{"missing-header-depth", "", []byte(strings.Replace(testHeader, `,"delegationDepth":0`, "", 1))},
		{"missing-header", "", []byte(row(0, "turn/start", `{}`))},
		{"empty-file", "", nil},
		{"seeded-without-cut", "", []byte(strings.Replace(testHeader, `"isSeeded":false`, `"isSeeded":true`, 1))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Read(context.Background(), file(t, tt.suffix, tt.data)); err == nil {
				t.Fatal("corruption accepted as a recoverable tail")
			}
		})
	}
}

func TestLimits(t *testing.T) {
	valid := testHeader + row(0, "turn/start", `{}`)
	for _, tt := range []struct {
		name                 string
		expanded, line, rows int
	}{
		{"expanded", len(valid) - 1, maxLine, maxEvents},
		{"line", maxExpanded, len(testHeader) - 1, maxEvents},
		{"events", maxExpanded, maxLine, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := readRecords(context.Background(), strings.NewReader(valid), tt.expanded, tt.line, tt.rows); err == nil {
				t.Fatal("limit not enforced")
			}
		})
	}
	for _, tt := range []struct {
		suffix string
		limit  int64
	}{{".zstd", maxCompressed}, {"", maxExpanded}} {
		path := file(t, tt.suffix, []byte(testHeader))
		if err := os.Truncate(path, tt.limit+1); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(context.Background(), path); err == nil {
			t.Fatal("source size cap not enforced")
		}
	}
	// A frame claiming a window above the decoder cap must fail before allocation.
	oversized := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0xa0, 0x01, 0x00, 0x00}
	if _, err := Read(context.Background(), file(t, ".zstd", oversized)); err == nil {
		t.Fatal("oversized decoder window accepted")
	}
}

type cancelReader struct {
	cancel context.CancelFunc
	data   []byte
}

func (r *cancelReader) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = r.data[n:]
	r.cancel()
	return n, nil
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Read(ctx, file(t, "", []byte(testHeader))); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	_, err := readRecords(ctx, &cancelReader{cancel: cancel, data: []byte(testHeader)}, maxExpanded, maxLine, maxEvents)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during read: %v", err)
	}
}

func event(kind, data, surface string, seq int64) Event {
	return Event{Type: kind, Data: json.RawMessage(data), SurfaceOp: json.RawMessage(surface), Seq: seq, Time: 1780000000000}
}

func TestOwnEventsUsesLastTaggedBoundary(t *testing.T) {
	log := &Log{Header: Header{IsSeeded: true}, Events: []Event{
		event("user/message", `{}`, `"append"`, 0),
		event("session/end-seed", `{"inherited":true}`, "", 1),
		event("assistant/message", `{}`, `"append"`, 2),
		event("session/end-seed", `{"inherited":true}`, "", 3),
		event("session/end-seed", `{}`, "", 4),
		event("user/message", `{}`, `"append"`, 5),
	}}
	if own := log.OwnEvents(); len(own) != 2 || own[0].Seq != 4 {
		t.Fatalf("incorrect child-owned prefix: %#v", own)
	}
	log.Header.IsSeeded = false
	if len(log.OwnEvents()) != len(log.Events) {
		t.Fatal("restore marker incorrectly hides unseeded session events")
	}
	log.Header.IsSeeded = true
	log.Events = log.Events[:1]
	if len(log.OwnEvents()) != 0 {
		t.Fatal("uncommitted inherited prefix exposed")
	}
}

func TestMessagesExcludeContextCompactionAndHiddenContent(t *testing.T) {
	log := &Log{Events: []Event{
		event("user/message", `{"source":{"kind":"user"},"content":"original prompt"}`, `"append"`, 0),
		event("user/message", `{"source":{"kind":"context"},"content":"injected secret"}`, `"append"`, 1),
		event("assistant/message", `{"message":{"content":[{"type":"reasoning","text":"private reasoning"},{"type":"text","text":"answer"},{"type":"image","text":"image secret"},{"type":"tool-call","text":"tool secret"}]},"stream":[{"text":"duplicate"}]}`, `"append"`, 2),
		event("user/message", `{"source":{"kind":"user"},"content":"replacement duplicate"}`, `{"replace":{"from":0,"to":2}}`, 3),
		event("assistant/message", `{"message":{"content":[{"type":"text","text":"replacement answer"}]}}`, `{"replace":{"from":0,"to":2}}`, 4),
		event("assistant/attempt", `{"content":"failed attempt"}`, `"append"`, 5),
		event("tool/result", `{"message":{"content":"tool output"}}`, `"append"`, 6),
		event("assistant/message", `{"message":{"content":[]},"usage":{"outputTokens":10}}`, `"append"`, 7),
		event("user/message", `{"content":"missing provenance"}`, `"append"`, 8),
		event("user/message", `{"source":{"kind":"user"},"content":"missing surface"}`, "", 9),
	}}
	messages := log.Messages()
	if len(messages) != 2 || messages[0].Text != "original prompt" || messages[1].Text != "answer" {
		t.Fatalf("transcript incorrectly projected: %#v", messages)
	}
}

func TestText(t *testing.T) {
	for _, tt := range []struct{ raw, want string }{
		{`"plain"`, "plain"},
		{`[{"type":"text","text":"one"},{"type":"reasoning","text":"hidden"},{"type":"text","text":"two"}]`, "one\ntwo"},
		{`[{"type":"image","text":"hidden"}]`, ""},
		{`{"text":"not a block array"}`, ""},
		{`null`, ""},
		{`{`, ""},
	} {
		if got := Text(json.RawMessage(tt.raw)); got != tt.want {
			t.Errorf("Text(%s) = %q; want %q", tt.raw, got, tt.want)
		}
	}
}

func TestFinalRecordWithoutNewline(t *testing.T) {
	data := strings.TrimSuffix(testHeader+row(0, "turn/start", `{}`), "\n")
	log, err := readRecords(context.Background(), strings.NewReader(data), maxExpanded, maxLine, maxEvents)
	if err != nil || log.Incomplete || len(log.Events) != 1 {
		t.Fatalf("valid final row rejected: %v", err)
	}
}

func TestRecordCrossesReadBuffer(t *testing.T) {
	content := strings.Repeat("session text ", 10000)
	data := testHeader + row(0, "user/message", fmt.Sprintf(`{"source":{"kind":"user"},"content":%q}`, content))
	log, err := Read(context.Background(), file(t, ".zstd", frame(t, data)))
	if err != nil {
		t.Fatal(err)
	}
	messages := log.Messages()
	if len(messages) != 1 || messages[0].Text != strings.TrimSpace(content) {
		t.Fatal("record crossing read buffers was corrupted")
	}
}

func TestSeededTranscriptExcludesAncestors(t *testing.T) {
	header := strings.Replace(testHeader, `"isSeeded":false`, `"isSeeded":true,"parentSession":"ancestor","origin":"subagent"`, 1)
	data := header + row(0, "user/message", `{"source":{"kind":"user"},"content":"ancestor text"}`) +
		row(1, "session/end-seed", `{"inherited":true}`) +
		row(2, "assistant/message", `{"message":{"content":"child text"}}`)
	log, err := Read(context.Background(), file(t, ".zstd", frame(t, data)))
	if err != nil {
		t.Fatal(err)
	}
	messages := log.Messages()
	if log.Header.ParentSession != "ancestor" || log.Header.Origin != "subagent" || len(messages) != 1 || messages[0].Text != "child text" {
		t.Fatal("lineage or transcript boundary was lost")
	}
}

func TestDecodeReadErrorIsNotTornTail(t *testing.T) {
	reader := io.MultiReader(strings.NewReader(testHeader), errorReader{})
	if _, err := readRecords(context.Background(), reader, maxExpanded, maxLine, maxEvents); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("read error masked: %v", err)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, os.ErrPermission }
