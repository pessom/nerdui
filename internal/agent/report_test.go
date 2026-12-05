// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"fmt"
	"testing"

	"github.com/pessom/nerdui/internal/notify"
)

// The outbox keeps the newest reports while the server is unreachable, sends them in
// batches, and puts a failed batch back in front.
func TestOutboxQueue(t *testing.T) {
	var o Outbox
	for i := range maxQueued + 5 {
		o.Notify(notify.Event{Title: fmt.Sprint(i)})
	}
	o.JobFinished("j1", "succeeded", "")
	r := o.take()
	if len(r.Events) != maxBatch || r.Events[0].Title != "5" || len(r.Jobs) != 1 {
		t.Fatalf("first batch: %d events from %q, %d jobs", len(r.Events), r.Events[0].Title, len(r.Jobs))
	}
	o.putBack(r)
	again := o.take()
	if again.Events[0].Title != "5" || len(again.Jobs) != 1 {
		t.Fatalf("after put back: %q, %d jobs", again.Events[0].Title, len(again.Jobs))
	}
	rest := 0
	for r := o.take(); len(r.Events) > 0; r = o.take() {
		rest += len(r.Events)
	}
	if rest != maxQueued-maxBatch {
		t.Fatalf("rest = %d", rest)
	}
}
