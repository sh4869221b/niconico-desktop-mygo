package main

import "testing"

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
