package main

import (
	"github.com/egoist/mygo"
	"testing"
)

func TestOfficialLoginWindowAllowsOnlyFirstPartyHTTPS(t *testing.T) {
	for _, raw := range []string{login, accountSettings, home, "https://account.nicovideo.jp:443/login"} {
		if !officialLoginWindowURL(raw) {
			t.Errorf("rejected official destination %s", raw)
		}
	}
	for _, raw := range []string{
		"http://account.nicovideo.jp/login",
		"https://account.nicovideo.jp.example.org/login",
		"https://account.nicovideo.jp:444/login",
		"https://other.example@account.nicovideo.jp/login",
		"https://nico.ms/sm9",
		"https://ch.nicovideo.jp/",
		"javascript:alert(1)",
	} {
		if officialLoginWindowURL(raw) {
			t.Errorf("accepted disallowed destination %s", raw)
		}
	}
}

func TestOfficialLoginWindowDoesNotTreatAccountChallengesAsSuccess(t *testing.T) {
	var visit officialLoginVisit
	visit.enter(login)
	for _, raw := range []string{login, "https://account.nicovideo.jp/verify", "https://account.nicovideo.jp/2fa"} {
		if visit.finish(raw) {
			t.Fatalf("unfinished account flow was treated as a return: %s", raw)
		}
	}
	if !visit.finish(home) || visit.finish(home) {
		t.Fatal("official return was not processed exactly once")
	}
}

func TestPlayerSignInDoesNotNavigateOrReplaceThePlayer(t *testing.T) {
	p := &playerWindow{mode: webPlayback, target: home + "watch/sm9"}
	b := &browser{player: p}
	event := &mygo.NavigateEvent{URL: login, UserInitiated: true}
	b.handlePlayerWebNavigation(p, event)
	if !event.DefaultPrevented() || b.player != p || p.target != home+"watch/sm9" || p.officialLogin.pending {
		t.Fatal("player sign-in did not preserve the current player")
	}
}
