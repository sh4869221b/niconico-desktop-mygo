package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

var errIncompleteCollection = errors.New("一覧全体を確認できなかったため、絞り込み結果を表示できません。再試行するか、公式ページを開いてください")
var errCollectionDeadline = errors.New("一覧全体の取得が制限時間を超えました")

const (
	collectionScanTimeout = 30 * time.Second
	collectionRetryDelay  = 250 * time.Millisecond
	collectionRefilterTTL = 30 * time.Second
	collectionRefilterMax = 500
)

func (c catalog) filterCollection(ctx context.Context, r screenRoute) (catalogPage, error) {
	return c.scanCollection(ctx, r, collectionScanTimeout, collectionRetryDelay)
}

func (c catalog) scanCollection(ctx context.Context, r screenRoute, budget, retryDelay time.Duration) (catalogPage, error) {
	const maxPages = 100
	scan, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	deadline, _ := scan.Deadline()
	query := strings.ToLower(r.collectionQuery)
	var result catalogPage
	var matches []card
	var total *int
	reusable := r.kind == screenList || r.kind == screenUser
	var videoIDs map[string]struct{}
	if reusable {
		videoIDs = make(map[string]struct{})
	}
	loaded := 0
	retryUsed := false
	for page := range maxPages {
		checkContext := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if scan.Err() != nil {
				return fmt.Errorf("%w（%d ページ目）。結果は表示できません", errCollectionDeadline, page+1)
			}
			return nil
		}
		if stopped := checkContext(); stopped != nil {
			return catalogPage{}, stopped
		}
		pageRoute := r.withPage(page)
		p, err := c.list(scan, pageRoute)
		if stopped := checkContext(); stopped != nil {
			return catalogPage{}, stopped
		}
		retriedPage := false
		// Retry a timed-out GET once for the entire scan. HTTP or API
		// errors, including rate limits, return their original guidance.
		if errors.Is(err, errCatalogTimeout) && !retryUsed && time.Until(deadline) > retryDelay {
			retryUsed, retriedPage = true, true
			timer := time.NewTimer(retryDelay)
			select {
			case <-scan.Done():
				timer.Stop()
			case <-timer.C:
			}
			if stopped := checkContext(); stopped != nil {
				return catalogPage{}, stopped
			}
			p, err = c.list(scan, pageRoute)
			if stopped := checkContext(); stopped != nil {
				return catalogPage{}, stopped
			}
		}
		if err != nil {
			if errors.Is(err, errCatalogListFormat) {
				attempts := 1
				if retriedPage {
					attempts++
				}
				err = fmt.Errorf("%w（このページの取得 %d 回）", err, attempts)
			}
			if errors.Is(err, catalogHTTPStatus(http.StatusTooManyRequests)) || errors.Is(err, catalogListAPIStatus(http.StatusTooManyRequests)) {
				return catalogPage{}, fmt.Errorf("一覧の %d ページ目で取得が制限されました。しばらく待ってから再試行してください。%w", page+1, err)
			}
			if retriedPage {
				return catalogPage{}, fmt.Errorf("一覧の %d ページ目を再試行しても取得できませんでした。%w", page+1, err)
			}
			return catalogPage{}, fmt.Errorf("一覧の %d ページ目を取得できませんでした。%w", page+1, err)
		}
		if page == 0 {
			result, total = p, p.total
		} else if (p.total == nil) != (total == nil) || total != nil && *p.total != *total {
			return catalogPage{}, errIncompleteCollection
		}
		loaded += p.rawCount
		if loaded > collectionRefilterMax {
			reusable = false
			if r.kind == screenList {
				videoIDs = nil
			}
		}
		if !p.collectionPaginationKnown || p.more && p.rawCount == 0 || total != nil && loaded > *total {
			return catalogPage{}, errIncompleteCollection
		}
		for _, item := range p.items {
			if item.masked {
				continue
			}
			if item.link == "" {
				reusable = false
				continue
			}
			if videoIDs != nil {
				// Offset pages can repeat an upload while their raw counts still
				// add up. The catalog builds lowercase watch links; bare numeric
				// watch aliases do not establish a canonical video identity.
				id := strings.TrimPrefix(item.link, home+"watch/")
				if nicourl.IsVideoID(id) {
					if _, seen := videoIDs[id]; seen {
						if r.kind == screenUser {
							return catalogPage{}, errIncompleteCollection
						}
						reusable = false
					}
					videoIDs[id] = struct{}{}
				} else {
					reusable = false
				}
			}
			if strings.Contains(strings.ToLower(item.title), query) {
				matches = append(matches, item)
			}
		}
		if !p.more {
			if total != nil && loaded != *total {
				return catalogPage{}, errIncompleteCollection
			}
			if stopped := checkContext(); stopped != nil {
				return catalogPage{}, stopped
			}
			result.items, result.more = matches, false
			result.emptyNotice = "条件に一致する動画はありません。"
			if reusable {
				result.collectionScanAt = time.Now()
			}
			return result, nil
		}
	}
	return catalogPage{}, errIncompleteCollection
}

// Reuse only the previous complete, anonymous scan. A stricter substring
// query cannot match any rows the previous query excluded.
func (b *browser) refilterCurrentCollection(next screenRoute, now time.Time) (catalogPage, bool) {
	if b.index < 0 || b.closed || b.official || b.busy || b.resultErr != nil ||
		next.kind != screenList && next.kind != screenUser {
		return catalogPage{}, false
	}
	current := b.navigation[b.index]
	previousQuery := strings.ToLower(current.collectionQuery)
	nextQuery := strings.ToLower(next.collectionQuery)
	current.collectionQuery, next.collectionQuery = "", ""
	p := b.result
	if current != next || previousQuery == "" || previousQuery == nextQuery ||
		!strings.Contains(nextQuery, previousQuery) || p.collectionScanAt.IsZero() ||
		!now.Before(p.collectionScanAt.Add(collectionRefilterTTL)) {
		return catalogPage{}, false
	}
	p.items = nil
	for _, item := range b.result.items {
		if strings.Contains(strings.ToLower(item.title), nextQuery) {
			p.items = append(p.items, item)
		}
	}
	p.collectionRefiltered = true
	return p, true
}

func (b *browser) retireCollectionScans(r screenRoute, err error) {
	if r.kind != screenList && r.kind != screenUser {
		return
	}
	hidden := false
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone} {
		hidden = hidden || errors.Is(err, catalogHTTPStatus(status)) || errors.Is(err, catalogListAPIStatus(status))
	}
	for i, visit := range b.nativeVisits {
		if visit == nil || !visit.hasPage {
			continue
		}
		previous := b.navigation[i]
		if previous.kind == r.kind && previous.key == r.key && previous.collectionQuery != "" {
			if hidden {
				visit.dropPage()
			} else {
				visit.page.collectionScanAt = time.Time{}
			}
		}
	}
}

type collectionFilterKey struct {
	kind       screenKind
	key, query string
}

type collectionFilterControls struct {
	open, focusInput, focusButton bool
}

func (b *browser) drawCollectionFilter(r screenRoute, p catalogPage, state *collectionFilterControls) {
	controls := ui.Row().Key(collectionFilterKey{r.kind, r.key, r.collectionQuery}).Style(s.Gap(8), s.Wrap(true), s.Align(s.Center))
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	query := ui.Local(controls, "collection title", func() string { return r.collectionQuery })
	controls.Children(func() {
		input := ui.TextInput(query).Placeholder("動画タイトル").Label("一覧全体の動画タイトル").Style(s.Width(230))
		if state.focusInput {
			state.focusInput = false
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			input.Focus()
		}
		term := strings.TrimSpace(*query)
		canFilter := term != "" && term != r.collectionQuery
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Button("絞り込む").Disabled(!canFilter).Clicked() || input.Submitted() && canFilter {
			next := r.withPage(0)
			next.collectionQuery = term
			b.openNative(next, true)
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.collectionQuery != "" && ui.Button("絞り込みを解除").Clicked() {
			next := r.withPage(0)
			next.collectionQuery = ""
			state.open, state.focusButton = false, true
			b.openNative(next, true)
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.collectionQuery == "" && ui.Button("閉じる").Label("絞り込み欄を閉じる").Clicked() {
			state.open, state.focusButton = false, true
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.collectionQuery != "" && !b.busy && b.resultErr == nil {
		ui.Textf("一覧全体から %d 件", len(p.items)).Role(ui.RoleStatus)
		if p.collectionRefiltered {
			ui.Text("直前に取得した公開一覧から絞り込みました。「更新」で最新の一覧を取得できます。")
		}
	}
}
