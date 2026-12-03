package mfgpuownership

import "testing"

// bufferedCopy is a deliberately conservative driver model. Recording the
// private copy and polling it do not submit it. A normal, ordered renderer
// submission must happen before the GPU can complete the copy.
type bufferedCopy struct {
	ticket                        Ticket
	attached, submitted, finished bool
}

func (c *bufferedCopy) submit(ticket Ticket) {
	if c.attached && c.ticket == ticket {
		c.submitted = true
	}
}

func (c *bufferedCopy) finish() {
	if c.submitted {
		c.finished = true
	}
}

type renderPass struct {
	drawn       bool
	forced      bool
	submitCopy  Ticket
	videoDamage Ticket
	visible     Ticket
}

// retainedRenderer models the early return on an unchanged scene. It
// has no self-scheduled passes, GPU flush, or completion wait. One accepted
// pass can carry a copy submission, even when it draws the old scene.
type retainedRenderer struct {
	queue       Queue
	reader      Reader
	copy        bufferedCopy
	allowSubmit bool
}

func (r *retainedRenderer) pass(available, sceneDamage bool) renderPass {
	if !available {
		return renderPass{visible: r.queue.Visible()}
	}
	var out renderPass
	if r.copy.finished {
		if ticket, adopted := r.reader.Complete(&r.queue); adopted {
			out.videoDamage = ticket
		}
		r.copy = bufferedCopy{}
	}
	out.visible = r.queue.Visible()
	out.drawn = sceneDamage || out.videoDamage.Serial != 0
	if r.copy.ticket.Serial == 0 {
		if t, ok := r.reader.Begin(&r.queue); ok {
			r.copy.ticket = t
		}
	}
	if r.copy.ticket.Serial != 0 && !r.copy.attached {
		if !out.drawn && r.allowSubmit {
			out.drawn, out.forced = true, true
		}
		if out.drawn {
			r.copy.attached = true
			out.submitCopy = r.copy.ticket
		}
	}
	return out
}

func readyPicture(t *testing.T, q *Queue) Ticket {
	t.Helper()
	id, ok := q.BeginWrite()
	if !ok || !q.Written(id) {
		t.Fatal("could not publish a producer-completed picture")
	}
	return id
}

func primeRetainedPicture(t *testing.T, q *Queue) Ticket {
	t.Helper()
	old := readyPicture(t, q)
	if got, ok := q.BeginRead(); !ok || got != old || !q.Read(got) {
		t.Fatal("could not select the already completed private picture")
	}
	return old
}

func assertIdlePass(t *testing.T, p renderPass, visible Ticket) {
	t.Helper()
	if p != (renderPass{visible: visible}) {
		t.Fatalf("pending or idle copy caused a draw, request or damage: %+v", p)
	}
}

func TestPrivateCopyStallsWhenEmptyDamageSkipsSubmission(t *testing.T) {
	var r retainedRenderer // models the path before a submission-only draw
	old := primeRetainedPicture(t, &r.queue)
	candidate := readyPicture(t, &r.queue)
	for range 8 {
		assertIdlePass(t, r.pass(true, false), old)
		r.copy.finish() // without a real submission, even this cannot advance
	}
	if r.copy.ticket != candidate || r.copy.finished || r.queue.Drained() {
		t.Fatal("unchanged scene incorrectly completed or released the pending copy")
	}
}

func TestPrivateCopyRequestsOneSubmissionAndDamagesOnlyOnCompletion(t *testing.T) {
	r := retainedRenderer{allowSubmit: true}
	old := primeRetainedPicture(t, &r.queue)
	candidate := readyPicture(t, &r.queue)
	request := renderPass{drawn: true, forced: true, submitCopy: candidate, visible: old}
	if got := r.pass(true, false); got != request {
		t.Fatalf("first eligible pass should submit the copy with the old picture: %+v", got)
	}
	// The renderer deferred the actual submission. Polling or an earlier
	// present does not count, and the owning pass keeps the one request.
	r.copy.submit(old)
	for range 4 {
		r.copy.finish()
		assertIdlePass(t, r.pass(true, false), old)
	}
	if r.queue.Drained() {
		t.Fatal("source slot retired before the renderer submitted the copy")
	}
	r.copy.submit(candidate)
	for range 4 {
		assertIdlePass(t, r.pass(true, false), old)
	}
	r.copy.finish()
	want := renderPass{drawn: true, videoDamage: candidate, visible: candidate}
	if got := r.pass(true, false); got != want || !r.queue.Drained() {
		t.Fatalf("completion should adopt and damage exactly once: %+v", got)
	}
	assertIdlePass(t, r.pass(true, false), candidate)
}

func TestPrivateCopyUsesAnExistingDrawAfterTheSurfaceResumes(t *testing.T) {
	r := retainedRenderer{allowSubmit: true}
	old := primeRetainedPicture(t, &r.queue)
	candidate := readyPicture(t, &r.queue)
	// The integration admits no new copy while hidden, zero-sized, or aside.
	for range 4 {
		assertIdlePass(t, r.pass(false, true), old)
	}
	if r.copy.ticket.Serial != 0 {
		t.Fatal("an unavailable surface recorded a private copy")
	}
	normal := renderPass{drawn: true, submitCopy: candidate, visible: old}
	if got := r.pass(true, true); got != normal {
		t.Fatalf("normal scene draw should carry the copy without another draw: %+v", got)
	}
	r.copy.submit(candidate)
	r.copy.finish()
	assertIdlePass(t, r.pass(false, false), old)
	want := renderPass{drawn: true, videoDamage: candidate, visible: candidate}
	if got := r.pass(true, false); got != want {
		t.Fatalf("expected one adoption on restoration: %+v", got)
	}
	assertIdlePass(t, r.pass(true, false), candidate)
}

func TestLatePrivateCopyAfterSeekOrCloseAddsNoDamage(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate func(*Queue)
	}{
		{"seek", (*Queue).Seek},
		{"close", (*Queue).Close},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := retainedRenderer{allowSubmit: true}
			primeRetainedPicture(t, &r.queue)
			stale := readyPicture(t, &r.queue)
			if got := r.pass(true, false); got.submitCopy != stale || !got.forced {
				t.Fatalf("old generation did not get one submission request: %+v", got)
			}
			tc.invalidate(&r.queue)
			assertIdlePass(t, r.pass(true, false), Ticket{})
			if r.queue.Drained() {
				t.Fatal("generation change reclaimed an unproven GPU read")
			}
			r.copy.submit(stale)
			r.copy.finish()
			assertIdlePass(t, r.pass(true, false), Ticket{})
			if !r.queue.Drained() {
				t.Fatal("confirmed stale reader did not release its slot")
			}
			if tc.name == "seek" {
				next := readyPicture(t, &r.queue)
				if got := r.pass(true, false); got.submitCopy != next || !got.forced || next.Generation == stale.Generation {
					t.Fatalf("fresh generation did not get its own one-shot request: %+v", got)
				}
				r.copy.submit(next)
				r.copy.finish()
				want := renderPass{drawn: true, videoDamage: next, visible: next}
				if got := r.pass(true, false); got != want {
					t.Fatalf("fresh completion did not restore the picture: %+v", got)
				}
			}
		})
	}
}
