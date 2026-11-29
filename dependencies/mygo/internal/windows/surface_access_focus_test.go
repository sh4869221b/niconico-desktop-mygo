//go:build windows && (amd64 || arm64)

package windows

import (
	"slices"
	"testing"
	"unsafe"

	"github.com/egoist/mygo/internal/platform"
)

func TestUIAFocusPublishesWinEventWithoutUIAEventSubscription(t *testing.T) {
	uiaOnce.Do(initUIA)
	access := &uiaTree{s: &surface{hwnd: 42}}
	access.root = newUIAElement(access)
	access.root.root = true
	t.Cleanup(func() {
		for _, node := range access.nodes {
			node.release()
		}
		access.root.release()
	})
	oldListening, oldNotify := listening, notifyWindowFocus
	t.Cleanup(func() { listening, notifyWindowFocus = oldListening, oldNotify })
	listening = func() bool { return false }
	var focusEvents []uint64
	notifyWindowFocus = func(hwnd uintptr) {
		if hwnd != access.s.hwnd || access.nodes[access.focus] == nil {
			t.Fatal("focus event did not identify the surface's current fragment")
		}
		focusEvents = append(focusEvents, access.focus)
	}
	tree := &platform.AccessTree{Nodes: []platform.AccessNode{
		{ID: 1, Parent: -1, Role: platform.RoleTextField, Label: "Search"},
		{ID: 2, Parent: -1, Role: platform.RoleButton, Label: "Tag"},
		{ID: 3, Parent: -1, Role: platform.RoleHeading, Label: "Results"},
	}, Focus: 1}
	access.quiet = true
	access.update(tree)
	access.quiet = false
	for _, id := range []uint64{2, 2, 3, 0} {
		tree.Focus = id
		access.update(tree)
	}
	if !slices.Equal(focusEvents, []uint64{2, 3}) {
		t.Fatalf("focus events = %v, want tag then results", focusEvents)
	}
}

func TestUIAPoliteAnnouncementUsesOnlyLiveRegionEvent(t *testing.T) {
	uiaOnce.Do(initUIA)
	access := &uiaTree{s: &surface{hwnd: 42}}
	access.root = newUIAElement(access)
	access.root.root = true
	oldListening, oldFocus := listening, notifyWindowFocus
	oldEvent, oldProperty := raiseUIAEvent, raiseUIAPropertyChange
	t.Cleanup(func() {
		listening, notifyWindowFocus = oldListening, oldFocus
		raiseUIAEvent, raiseUIAPropertyChange = oldEvent, oldProperty
		for _, node := range access.nodes {
			node.release()
		}
		access.root.release()
	})
	listening = func() bool { return true }
	var announcements []string
	var automationFocus, winFocus, nameChanges []uint64
	notifyWindowFocus = func(hwnd uintptr) { winFocus = append(winFocus, access.focus) }
	raiseUIAEvent = func(e *uiaElement, event uintptr) bool {
		switch event {
		case uiaLiveRegionChangedEvent:
			if e.n.ID != announcerID {
				t.Fatalf("expected the polite region, got node %d", e.n.ID)
			}
			var name variant
			e.property(uiaNameProperty, &name)
			announcements = append(announcements, bstrString(uintptr(name.Val)))
			procVariantClear.Call(uintptr(unsafe.Pointer(&name)))
		case uiaFocusChangedEvent:
			automationFocus = append(automationFocus, e.n.ID)
		}
		return true
	}
	raiseUIAPropertyChange = func(e *uiaElement, property int, _, _ variant) {
		if property == uiaNameProperty {
			nameChanges = append(nameChanges, e.n.ID)
		}
	}
	tree := &platform.AccessTree{Nodes: []platform.AccessNode{
		{ID: 1, Parent: -1, Role: platform.RoleHeading, Label: "Results"},
	}}
	access.quiet = true
	access.update(tree)
	access.quiet = false
	const done = "1 result"
	want := []string{"Loading", done, done, "0 results", "Network error"}
	for i, message := range want {
		if i == 1 {
			tree.Nodes[0].Label = "Tag results"
			tree.Focus = 1
		}
		tree.Announcements = []string{message}
		access.update(tree)
		tree.Announcements = nil
		access.update(tree) // repaint with no new announcement
		if len(announcements) != i+1 {
			t.Fatalf("after %q and repaint, got %v", message, announcements)
		}
	}
	if !slices.Equal(announcements, want) {
		t.Fatalf("live-region messages = %q, want %q", announcements, want)
	}
	if !slices.Equal(nameChanges, []uint64{1}) {
		t.Fatalf("Name changes = %v, want only the ordinary heading", nameChanges)
	}
	if !slices.Equal(automationFocus, []uint64{1}) || !slices.Equal(winFocus, []uint64{1}) {
		t.Fatalf("focus notifications changed: UIA %v, WinEvent %v", automationFocus, winFocus)
	}
}
