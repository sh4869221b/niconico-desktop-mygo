package authdemo

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func newAttempt(t *testing.T, timeout time.Duration) *Attempt {
	t.Helper()
	attempt, err := Start(timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { attempt.Cancel() })
	return attempt
}

var browser = &http.Client{
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       3 * time.Second,
}

func providerDecision(t *testing.T, attempt *Attempt, decision string) string {
	t.Helper()
	page, _ := url.Parse(attempt.URL)
	req, err := http.NewRequest(http.MethodPost, attempt.URL, strings.NewReader("decision="+decision))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+page.Host)
	response, err := browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Set-Cookie") != "" {
		t.Fatalf("provider response %s", response.Status)
	}
	location, err := response.Location()
	if err != nil {
		t.Fatal(err)
	}
	return location.String()
}

func waitResult(t *testing.T, attempt *Attempt, want Result) {
	t.Helper()
	select {
	case got := <-attempt.Done:
		if got != want {
			t.Fatalf("result = %v, want %v", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no terminal result")
	}
}

func readStatus(raw string) (int, error) {
	response, err := browser.Get(raw)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, response.Body)
	return response.StatusCode, err
}

func TestLoopbackProviderDecisionsAndDuplicateCallbacks(t *testing.T) {
	for decision, want := range map[string]Result{"approve": Success, "deny": Denied} {
		t.Run(decision, func(t *testing.T) {
			attempt := newAttempt(t, time.Minute)
			page, _ := url.Parse(attempt.URL)
			ip, _, _ := net.SplitHostPort(page.Host)
			if page.Scheme != "http" || ip != "127.0.0.1" {
				t.Fatalf("provider bound outside loopback: %s", page.Host)
			}
			pageResponse, err := browser.Get(attempt.URL)
			if err != nil {
				t.Fatal(err)
			}
			pageResponse.Body.Close()
			if pageResponse.StatusCode != http.StatusOK || pageResponse.Header.Get("Referrer-Policy") != "same-origin" {
				t.Fatalf("provider form cannot return same-origin POST: %s", pageResponse.Status)
			}
			callback := providerDecision(t, attempt, decision)
			bad, _ := url.Parse(callback)
			query := bad.Query()
			query.Set("state", "wrong")
			bad.RawQuery = query.Encode()
			if status, err := readStatus(bad.String()); err != nil || status != http.StatusBadRequest {
				t.Fatalf("mismatched state: %d %v", status, err)
			}
			select {
			case got := <-attempt.Done:
				t.Fatalf("mismatched state completed attempt: %v", got)
			default:
			}
			var wg sync.WaitGroup
			accepted := make(chan bool, 8)
			for range cap(accepted) {
				wg.Go(func() {
					status, _ := readStatus(callback)
					accepted <- status == http.StatusOK
				})
			}
			wg.Wait()
			close(accepted)
			count := 0
			for ok := range accepted {
				if ok {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("accepted %d callbacks", count)
			}
			waitResult(t, attempt, want)
			select {
			case got := <-attempt.Done:
				t.Fatalf("duplicate result: %v", got)
			default:
			}
		})
	}
}

func TestCanceledAndExpiredCallbacksCannotCompleteRetry(t *testing.T) {
	for _, test := range []struct {
		timeout time.Duration
		want    Result
	}{{time.Minute, Canceled}, {200 * time.Millisecond, TimedOut}} {
		t.Run(fmt.Sprint(test.want), func(t *testing.T) {
			old := newAttempt(t, test.timeout)
			callback, _ := url.Parse(providerDecision(t, old, "approve"))
			if test.want == Canceled && !old.Cancel() {
				t.Fatal("cancel lost before callback")
			}
			waitResult(t, old, test.want)
			if status, _ := readStatus(callback.String()); status == http.StatusOK {
				t.Fatal("late callback was accepted")
			}
			retry := newAttempt(t, time.Minute)
			page, _ := url.Parse(retry.URL)
			callback.Host = page.Host
			if status, err := readStatus(callback.String()); err != nil || status != http.StatusBadRequest {
				t.Fatalf("old state on current listener: %d %v", status, err)
			}
			if status, err := readStatus(providerDecision(t, retry, "approve")); err != nil || status != http.StatusOK {
				t.Fatalf("retry callback: %d %v", status, err)
			}
			waitResult(t, retry, Success)
		})
	}
}
