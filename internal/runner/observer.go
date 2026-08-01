package runner

import "sync"

// RunEvent is a durable lifecycle signal for board-backed agent runs. It is
// deliberately smaller than the process tracker so observers can project only
// human-safe milestones, such as acceptance results, into other surfaces.
type RunEvent struct {
	Phase     string   `json:"phase"`
	TaskID    string   `json:"taskId"`
	BoardName string   `json:"boardName,omitempty"`
	TaskTitle string   `json:"taskTitle,omitempty"`
	Project   string   `json:"project,omitempty"`
	Tool      string   `json:"tool,omitempty"`
	Model     string   `json:"model,omitempty"`
	Role      string   `json:"role,omitempty"`
	Review    bool     `json:"review,omitempty"`
	Iteration int      `json:"iteration,omitempty"`
	Status    string   `json:"status,omitempty"`
	Failed    []string `json:"failed,omitempty"`
	Output    string   `json:"output,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type RunObserver func(RunEvent)

var runObserver struct {
	sync.RWMutex
	fn RunObserver
}

func SetRunObserver(observer RunObserver) {
	runObserver.Lock()
	runObserver.fn = observer
	runObserver.Unlock()
}

func notifyRun(event RunEvent) {
	runObserver.RLock()
	observer := runObserver.fn
	runObserver.RUnlock()
	if observer != nil {
		observer(event)
	}
}
