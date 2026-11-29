package main

import (
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

type searchInput struct {
	field, term, draft string
	active, byTag      bool
}

func (b *browser) showSearchRoute(r screenRoute) {
	input := &b.searchInput
	active := r.isSearchPage()
	byTag := active && strings.HasPrefix(r.link, home+"tag/")
	term := ""
	if active {
		term = r.key
	}
	if input.active == active && input.term == term && input.byTag == byTag {
		return
	}
	if !input.active || input.field != input.term {
		input.draft = input.field
	}
	input.active, input.byTag, input.term = active, byTag, term
	if active {
		input.field = term
	} else {
		input.field = input.draft
	}
}

func (b *browser) search(byTag bool) {
	input := &b.searchInput
	displayed := input.active && input.field == input.term
	var target string
	if displayed {
		// Search terms from result pages can resemble navigation input or
		// contain significant spaces. Reuse them as exact terms.
		target = nicourl.Search(input.term, byTag)
	} else {
		target = nicourl.Resolve(input.field, byTag)
	}
	if target == "" {
		b.reportStatus("検索語・タグ・動画ID、またはニコニコ公式のHTTPS URLを入力してください。")
		return
	}
	if !displayed {
		input.draft, input.field = "", input.term
	}
	b.navigate(target)
}
