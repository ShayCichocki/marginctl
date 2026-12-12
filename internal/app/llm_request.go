package app

import (
	"context"
	"time"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

// llmPhase is where the one LLM request stands.
type llmPhase uint8

const (
	llmIdle      llmPhase = iota // nothing in flight
	llmWaiting                   // dispatched; no stream has opened
	llmStreaming                 // a report stream is open and delivering deltas
)

// llmRequest is the state of the one in-flight (or last) LLM request. Its
// lifecycle fields (phase, status, started, streamCh, cancelFn, id, operation,
// targetFingerprint) are written only by the methods below
// (TestLLMRequestFieldsWrittenOnlyByItsMethods), so a finished request can
// never keep a live stream channel or cancel function.
type llmRequest struct {
	phase llmPhase
	// status is the short base label for the in-flight request (e.g. "Checking
	// continuity"); the animated spinner + elapsed time + cancel hint are composed
	// around it in llmStatusLine().
	status  string
	started time.Time
	spinner int
	// streamBuf accumulates a streaming text result (continuity/summarize) as
	// deltas arrive; the results pane re-renders it on each token. streamCh is the
	// live event channel the delta handler re-subscribes to (nil unless streaming).
	streamBuf string
	streamCh  llmcmd.StreamChan
	// cancelFn aborts the in-flight LLM request (nil exactly when idle).
	cancelFn context.CancelFunc
	// id is a monotonic dispatch counter: it is the RequestID of each request's
	// operation and is bumped on cancellation, so a late or aborted result is
	// identified as stale and dropped.
	id int
	// operation is the identity of the last dispatched request.
	operation command.Operation
	// targetFingerprint is operation.Target's fingerprint at dispatch (zero when
	// there is no target). It lives here, not in command.Operation, because
	// command imports only the standard library. It is meaningful only together
	// with id: targetUnchanged is reached only after the request-id check.
	targetFingerprint fsutil.Fingerprint
}

// busy reports whether a request is in flight (waiting or streaming).
func (r *llmRequest) busy() bool { return r.phase != llmIdle }

// start dispatches a new request labelled status. identify receives the new
// request id and returns the request's operation and its target's fingerprint.
// start returns the request's context, which cancel and finish end. Any
// earlier request's context is released first.
func (r *llmRequest) start(status string, identify func(reqID int) (command.Operation, fsutil.Fingerprint)) (context.Context, command.Operation) {
	r.finish()
	r.id++
	ctx, cancel := context.WithCancel(context.Background())
	r.phase, r.cancelFn, r.streamCh = llmWaiting, cancel, nil
	r.status, r.started, r.spinner = status, time.Now(), 0
	r.operation, r.targetFingerprint = identify(r.id)
	return ctx, r.operation
}

// streamOpened moves a waiting request to streaming on ch, seeding the stream
// buffer with prefix. Only a waiting request opens a stream: it reports false,
// and changes nothing, for a request that already streams or has finished.
func (r *llmRequest) streamOpened(ch llmcmd.StreamChan, prefix string) bool {
	if r.phase != llmWaiting {
		return false
	}
	r.phase, r.streamCh = llmStreaming, ch
	r.streamBuf = prefix
	return true
}

// finish ends the request after its last message arrived. Its context is
// released; the request id stays, so the result just shown keeps its identity.
func (r *llmRequest) finish() {
	if r.cancelFn != nil {
		r.cancelFn()
	}
	r.phase, r.cancelFn, r.streamCh, r.status = llmIdle, nil, nil, ""
}

// cancel aborts the in-flight request (if any) and bumps the id so its late
// result is recognized as stale and dropped. Safe to call when idle.
func (r *llmRequest) cancel() {
	r.finish()
	r.id++
}

// retired is the idle request that replaces r when the project changes: every
// result r is waiting for carries an older id.
func (r llmRequest) retired() llmRequest {
	return llmRequest{id: r.id + 1}
}
