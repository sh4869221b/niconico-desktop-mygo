package nicourl

import "testing"

func TestSearch(t *testing.T) {
	for _, c := range []struct {
		in   string
		tag  bool
		want string
	}{
		{"猫 動画", false, Home + "search/%E7%8C%AB%20%E5%8B%95%E7%94%BB"},
		{" 初音ミク ", true, Home + "tag/%E5%88%9D%E9%9F%B3%E3%83%9F%E3%82%AF"},
		{"C++ / #", true, Home + "tag/C%2B%2B%20%2F%20%23"},
		{"SM9", false, Home + "watch/sm9"}, {"SM9", true, Home + "tag/SM9"},
		{"user/12/video", false, Home + "user/12/video"}, {"nico.ms/sm9", false, "https://nico.ms/sm9"},
		{"https://www.nicovideo.jp/watch/sm9", true, ""}, {"..", true, ""}, {"a\nb", false, ""},
	} {
		if got := Resolve(c.in, c.tag); got != c.want {
			t.Errorf("Resolve(%q, %v) = %q; want %q", c.in, c.tag, got, c.want)
		}
	}
}

func TestNavigationAllowList(t *testing.T) {
	for _, raw := range []string{Home, "https://nicovideo.jp/", "https://sp.nicovideo.jp/watch/sm9",
		"https://video.nicovideo.jp/", "https://ch.nicovideo.jp/", "https://account.nicovideo.jp/login",
		"https://WWW.NICOVIDEO.JP:443/watch/sm9", "https://nico.ms/sm9"} {
		if ParseNavigation(raw) == nil {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, raw := range []string{"http://www.nicovideo.jp/", "//www.nicovideo.jp/", "https://www.nicovideo.jp.evil.test/",
		"https://www.nicovideo.jp@evil.test/", "https://evil.test@www.nicovideo.jp/", "https://www.nicovideo.jp:8443/",
		"https://www.nicovideo.jp:/", "https://www.nicovideo.jp\\@evil.test/", "javascript:alert(1)", "file:///tmp/x", "ms-settings:"} {
		if ParseNavigation(raw) != nil || Resolve(raw, false) != "" {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestSearchKeepsExactTagFromVideoMetadata(t *testing.T) {
	if got := Search(" C++ ", true); got != Home+"tag/%20C%2B%2B%20" {
		t.Fatalf("encoded exact tag = %q", got)
	}
	if got := Resolve(" C++ ", true); got != Home+"tag/C%2B%2B" {
		t.Fatalf("resolved search-box input = %q", got)
	}
}

func TestPopupRequiresUserGestureExceptForAccount(t *testing.T) {
	for _, tc := range []struct {
		target           string
		gesture, allowed bool
	}{
		{Home + "watch/sm9", true, true},
		{Home + "watch/sm9", false, false},
		{"https://ACCOUNT.nicovideo.jp:443/login", false, true},
		{"https://account.nicovideo.jp:444/login", true, false},
		{"http://account.nicovideo.jp/login", false, false},
		{"https://account.nicovideo.jp@example.org/", true, false},
		{"https://account.nicovideo.jp.example.org/", false, false},
		{"file:///watch/sm9", true, false},
	} {
		if got := ParsePopup(tc.target, tc.gesture); (got != nil) != tc.allowed {
			t.Errorf("ParsePopup(%q, %t) = %v", tc.target, tc.gesture, got)
		}
	}
}
