package main

import (
	"slices"
	"time"
)

// pollTiming separates client contention and pacing, connection setup, and the
// Modbus exchange. A connection attempt can fail before any request is sent.
type pollTiming struct {
	wait, connect, response time.Duration
	connecting              bool
}

// durationWindow retains the most recent durations without growing in memory.
type durationWindow struct {
	values      [cadenceWindowSize]time.Duration
	count, next int
}

func (w *durationWindow) add(value time.Duration) {
	w.values[w.next] = value
	w.next = (w.next + 1) % len(w.values)
	if w.count < len(w.values) {
		w.count++
	}
}

func (w *durationWindow) median() time.Duration {
	if w.count == 0 {
		return 0
	}
	values := slices.Clone(w.values[:w.count])
	slices.Sort(values)
	middle := w.count / 2
	if w.count%2 == 0 {
		return values[middle-1] + (values[middle]-values[middle-1])/2
	}
	return values[middle]
}

// pollDiagnostics tracks completed scheduled attempts, including failures.
type pollDiagnostics struct {
	attempts, timeouts, responses, connections uint64
	lastConnect                                time.Duration
	wait, response                             durationWindow
}

type pollDiagnosticsSnapshot struct {
	Attempts, Timeouts, Responses, Connections uint64
	MedianWait, LastConnect, MedianResponse    time.Duration
}

func (d *pollDiagnostics) snapshot() pollDiagnosticsSnapshot {
	return pollDiagnosticsSnapshot{
		Attempts: d.attempts, Timeouts: d.timeouts,
		Responses: d.responses, Connections: d.connections,
		MedianWait: d.wait.median(), LastConnect: d.lastConnect,
		MedianResponse: d.response.median(),
	}
}

// windowLocked returns the shared cadence and diagnostics history for a group.
func (p *pollingCadence) windowLocked(unit byte, group string) *cadenceWindow {
	if p.windows == nil {
		p.windows = make(map[cadenceKey]*cadenceWindow)
	}
	key := cadenceKey{unit, group}
	w := p.windows[key]
	if w == nil {
		w = new(cadenceWindow)
		p.windows[key] = w
	}
	return w
}

func (p *pollingCadence) recordAttempt(unit byte, group string, timing pollTiming, valid, timeout bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := &p.windowLocked(unit, group).diagnostics
	d.attempts++
	d.wait.add(timing.wait)
	if timeout {
		d.timeouts++
	}
	if timing.connecting {
		d.connections++
		d.lastConnect = timing.connect
	}
	if valid {
		d.responses++
		d.response.add(timing.response)
	}
}
