package mfgpuownership

import (
	"testing"
	"time"
)

func TestRetainUntilBothGPUCompletions(t *testing.T) {
	var q Queue
	first, ok := q.BeginWrite()
	if _, read := q.BeginRead(); !ok || read || q.Visible().Serial != 0 {
		t.Fatal("writer submission became eligible for display")
	}
	if !q.Written(first) {
		t.Fatal("completed producer write not published")
	}
	read, ok := q.BeginRead()
	if !ok || read != first || q.Visible().Serial != 0 {
		t.Fatal("copy submission became eligible for display")
	}
	second, ok := q.BeginWrite()
	if !ok || second.Slot == read.Slot {
		t.Fatal("reader's source slot was overwritten")
	}
	if _, ok := q.BeginWrite(); ok {
		t.Fatal("a full queue allowed a further write")
	}
	if !q.Read(read) || q.Visible() != first {
		t.Fatal("private completion did not become visible")
	}
	results := make(chan Ticket, 12)
	go func() {
		for range cap(results) {
			results <- q.Visible()
		}
		close(results)
	}()
	for range cap(results) {
		select {
		case shown := <-results:
			if shown != first {
				t.Fatal("held producer changed the displayed picture")
			}
		case <-time.After(time.Second):
			t.Fatal("view blocked while the producer was held")
		}
	}
	if !q.Written(second) || q.Visible() != first {
		t.Fatal("producer completion alone replaced the retained picture")
	}
	if next, ok := q.BeginRead(); !ok || next != second || !q.Read(next) || q.Visible() != second {
		t.Fatal("second consumer completion was not accepted")
	}
}

func TestSeekCloseAndFailureRetireOnlyProvenWork(t *testing.T) {
	var q Queue
	first, _ := q.BeginWrite()
	q.Written(first)
	reader, _ := q.BeginRead()
	writer, _ := q.BeginWrite()
	q.Seek()
	if q.Written(writer) || q.Visible().Serial != 0 || q.Drained() {
		t.Fatal("seek published old work or drained early")
	}
	newWriter, ok := q.BeginWrite()
	if !ok || newWriter.Slot == reader.Slot || newWriter.Generation == reader.Generation || q.Written(writer) {
		t.Fatal("new generation reused a pending read or accepted a duplicate completion")
	}
	q.Close()
	if _, ok := q.BeginWrite(); q.Read(reader) || ok || q.Drained() {
		t.Fatal("closing published a stale reader or drained a pending writer")
	}
	if q.Written(newWriter) || !q.Drained() {
		t.Fatal("closing could not drain the final native completion")
	}
	var removed Queue
	active, _ := removed.BeginWrite()
	removed.Fail()
	if _, ok := removed.BeginWrite(); removed.Written(active) || ok || removed.Drained() {
		t.Fatal("device failure made an uncertain slot reusable")
	}
}

func TestNewerReadySlotWins(t *testing.T) {
	var q Queue
	older, _ := q.BeginWrite()
	newer, _ := q.BeginWrite()
	q.Written(older)
	q.Written(newer)
	read, ok := q.BeginRead()
	if !ok || read != newer {
		t.Fatal("reader did not select the newest completed producer slot")
	}
	replacement, ok := q.BeginWrite()
	if !ok || replacement.Slot != older.Slot || q.Written(older) {
		t.Fatal("old unclaimed work did not retire with its original ticket")
	}
}

func TestOlderGPUCompletionCannotRollBackTheVisibleFrame(t *testing.T) {
	var q Queue
	older, _ := q.BeginWrite()
	newer, _ := q.BeginWrite()
	q.Written(newer)
	read, ok := q.BeginRead()
	if !ok || read != newer || !q.Written(older) || !q.Read(read) {
		t.Fatal("could not model a reversed GPU completion")
	}
	if _, ok := q.BeginRead(); ok || q.Visible() != newer || !q.Drained() {
		t.Fatal("an older submission rolled back an already displayed picture")
	}
}

func TestLateOwnerCannotReserveInTheNextGeneration(t *testing.T) {
	var q Queue
	captured := q.Generation()
	q.Seek()
	if _, ok := q.BeginWriteAt(captured); ok || !q.Drained() {
		t.Fatal("an MF sample from before seek could claim a new slot")
	}
	if _, ok := q.BeginWriteAt(q.Generation()); !ok {
		t.Fatal("current-generation MF sample was refused")
	}
}
