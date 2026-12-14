package main

import (
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"golang.org/x/net/html"
	"golang.org/x/net/idna"
)

var descriptionReferences = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|//|(?:www\.|sp\.)?nicovideo\.jp/|nico\.ms/)[^\s\p{Z}<>“”"「」『』、。！？，；]+|(?:mylist/|(?:watch/)?(?:sm|nm|so))[0-9]+`)

type descriptionPart struct {
	text    string
	link    card
	omitted bool
}

func descriptionLink(raw string) (card, string) {
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "http://"):
		raw = "https://" + raw[len("http://"):]
	case strings.HasPrefix(raw, "//"):
		raw = "https:" + raw
	case strings.HasPrefix(raw, "/"):
		raw = strings.TrimSuffix(home, "/") + raw
	default:
		if link := nicourl.ExpandShortPath(raw); link != "" {
			raw = link
		} else if !strings.Contains(raw, ":") {
			raw = "https://" + raw
		}
	}
	x := classifyEntryURL(raw)
	link, kind, r := x.canonical, x.kind, x.route
	switch {
	case r.kind == screenVideo:
		if strings.Contains(r.target, "?") {
			u, _ := url.Parse(r.target)
			if from := u.Query().Get("from"); from != "" {
				link += "?" + url.Values{"from": {from}}.Encode()
			}
		}
	case (kind == "タグ検索" || kind == "キーワード検索") && (r.kind == screenSearch || r.officialBrowse):
	case kind == "マイリスト" && r.browsesInMain():
	case kind == "ユーザー" && r.browsesInMain():
	default:
		return card{}, ""
	}
	label := strings.TrimPrefix(link, home)
	label = strings.TrimPrefix(label, "watch/")
	return card{link: r.target, title: label}, link
}

func referenceNeighbor(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' ||
		strings.ContainsRune("_@%:/+-=?&#", rune(b))
}

func plainDescription(value string) (string, []card, []descriptionPart) {
	if value == "" {
		return "", nil, nil
	}
	var text, plain strings.Builder
	var links []card
	var parts []descriptionPart
	seen := make(map[string]bool)
	omitted := false
	add := func(raw string, allowExternal bool) card {
		link, key := descriptionLink(raw)
		if key == "" && allowExternal {
			if target := descriptionExternalURL(raw); target != "" {
				return card{link: target, title: target, external: true}
			}
		}
		if key != "" && !seen[key] {
			if len(links) >= 24 {
				omitted = true
				return card{}
			}
			links = append(links, link)
			seen[key] = true
		}
		return link
	}
	interactive := 0
	write := func(s string, link card) {
		text.WriteString(s)
		if link.link != "" && interactive >= 64 {
			omitted = true
		}
		if link.link == "" || interactive >= 64 {
			plain.WriteString(s)
			return
		}
		if plain.Len() != 0 {
			parts = append(parts, descriptionPart{text: plain.String()})
			plain.Reset()
		}
		parts = append(parts, descriptionPart{text: s, link: link})
		interactive++
	}
	writeText := func(s string) {
		start := 0
		for _, match := range descriptionReferences.FindAllStringIndex(s, -1) {
			lo, hi := match[0], match[1]
			if lo > 0 && (referenceNeighbor(s[lo-1]) || s[lo-1] == '.') ||
				hi < len(s) && (referenceNeighbor(s[hi]) || s[hi] == '.' && hi+1 < len(s) && referenceNeighbor(s[hi+1])) {
				continue
			}
			raw := strings.TrimRight(s[lo:hi], "。．、！？：；,.)]}!?;）】」")
			if link := add(raw, false); link.link != "" {
				write(s[start:lo], card{})
				write(raw, link)
				start = lo + len(raw)
			}
		}
		write(s[start:], card{})
	}
	z := html.NewTokenizer(strings.NewReader(value))
	var ignored string
	var anchor card
	var inAnchor bool
	for {
		switch z.Next() {
		case html.ErrorToken:
			if plain.Len() != 0 {
				parts = append(parts, descriptionPart{text: plain.String()})
			}
			if len(parts) > 0 {
				parts[0].text = strings.TrimLeftFunc(parts[0].text, unicode.IsSpace)
				parts[len(parts)-1].text = strings.TrimRightFunc(parts[len(parts)-1].text, unicode.IsSpace)
			}
			if omitted {
				parts = append(parts, descriptionPart{omitted: true})
			}
			return strings.TrimSpace(text.String()), links, parts
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if ignored != "" {
				continue
			}
			switch t.Data {
			case "script", "style":
				ignored = t.Data
			case "br", "p", "div":
				write("\n", card{})
			case "a":
				inAnchor, anchor = true, card{}
				for _, attr := range t.Attr {
					if attr.Key == "href" {
						anchor = add(attr.Val, true)
					}
				}
			}
		case html.EndTagToken:
			switch tag := z.Token().Data; tag {
			case ignored:
				ignored = ""
			case "a":
				inAnchor = false
			}
		case html.TextToken:
			if ignored != "" {
				continue
			}
			if inAnchor {
				write(string(z.Text()), anchor)
			} else {
				writeText(string(z.Text()))
			}
		}
	}
}

func (b *browser) followDescription(target string) {
	if routeFor(target).kind == screenVideo {
		b.openPlayer(target)
		return
	}
	b.browseInMain(target)
}

func (b *browser) browseInMain(target string) {
	b.navigate(target)
	if b.win != nil {
		b.win.Show()
		b.win.Focus()
	}
}

func (b *browser) drawDescription(parts []descriptionPart, sources ...string) {
	c := ui.Current()
	ui.RichText(func() {
		for i, part := range parts {
			if part.text == "" {
				continue
			}
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if part.link.link == "" {
				ui.Text(part.text)
			} else if part.link.external {
				ui.Text(part.text + " （外部: " + part.link.link + "）")
				ui.Link(" [外部URLをコピー]", "").Key(i).Label("外部URLをコピー: " + part.link.link).OnClick(func() {
					c.WriteClipboardThen(part.link.link, func(err error) {
						if err != nil {
							b.reportStatus("クリップボードにコピーできませんでした。")
						} else {
							b.reportStatus("外部URLをコピーしました。")
						}
						// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
					})
				})
			} else {
				ui.Link(part.text, "").Key(i).Label(strings.TrimSpace(part.text)).Description(part.link.title + " · " + descriptionAction(part.link.link)).OnClick(func() { b.followDescription(part.link.link) })
			}
		}
	}).Style(style.Wrap(true))
	for _, part := range parts {
		if !part.omitted {
			continue
		}
		ui.Text("一部のリンクを省略しています。公式プレーヤーの概要から残りを確認できます。").Role(ui.RoleStatus)
		source := b.current()
		if len(sources) > 0 {
			source = sources[0]
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if routeFor(source).kind == screenVideo {
			ui.Button("公式プレーヤーで概要を確認").OnClick(func() { b.openPlayerMode(source, webPlayback) })
		}
		break
	}
}

func descriptionAction(target string) string {
	if routeFor(target).kind == screenVideo {
		return "動画を再生"
	}
	return "一覧を開く"
}

// External destinations are displayed and copied, never sent through the app's session.
func descriptionExternalURL(raw string) string {
	if len(raw) > 8192 || strings.Contains(raw, "\\") || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	host := u.Hostname()
	if net.ParseIP(host) == nil {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil {
			return ""
		}
	}
	if port := u.Port(); port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u.Host = host
	return u.String()
}
