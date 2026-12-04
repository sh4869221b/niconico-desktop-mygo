//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_canary

package windows

import (
	"errors"
	"os"
	"testing"

	"github.com/egoist/mygo/internal/authsta"
)

func TestAuthSTAEnvironmentUsesAcceptedOptions(t *testing.T) {
	requested := webViewEnvironmentConfig{userData: "synthetic", language: "en-US", arguments: "--synthetic"}
	for _, mode := range []string{"success", "start failure", "callback failure"} {
		t.Run(mode, func(t *testing.T) {
			var launched []webViewEnvironmentConfig
			var complete func(uintptr, error)
			fail := errors.New("synthetic environment failure")
			launch := func(config webViewEnvironmentConfig, done func(uintptr, error)) error {
				launched = append(launched, config)
				if mode == "start failure" && len(launched) == 1 {
					return fail
				}
				complete = done
				return nil
			}
			var accepted webViewEnvironmentConfig
			var callbacks int
			err := createEnvironmentAttempt(requested, launch, func(env uintptr, config webViewEnvironmentConfig, err error) {
				if env != 1 || err != nil {
					t.Fatalf("completion reported env=%d error=%v", env, err)
				}
				callbacks++
				accepted = config
			})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "callback failure" {
				complete(0, fail)
			}
			complete(1, nil)
			want := requested
			attempts := 1
			if mode != "success" {
				want = webViewEnvironmentConfig{userData: requested.userData}
				attempts = 2
			}
			if len(launched) != attempts || launched[0] != requested || launched[attempts-1] != want || accepted != want || callbacks != 1 {
				t.Fatalf("incorrect attempt sequence or accepted configuration: attempts=%d callbacks=%d", len(launched), callbacks)
			}
		})
	}
}

func TestAuthSTAApplicationAcceptsConfiguredLanguage(t *testing.T) {
	for _, name := range []string{"WEBVIEW2_USER_DATA_FOLDER", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "WEBVIEW2_PIPE_FOR_SCRIPT_DEBUGGER"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Skip("WebView2 override is set")
		}
	}

	// Snapshotting options must not dereference the main environment pointer.
	b := &Backend{
		env:       1,
		languages: []string{"ja-JP"},
		envConfig: webViewEnvironmentConfig{userData: "synthetic", language: "en-US"},
	}
	app := appController{b}
	store := &dataStore{b: b, profile: "synthetic"}
	if read, err := app.DiagnosticCookieReader(store, nil); read == nil || err != nil {
		t.Fatalf("normal configured language was rejected: %v", err)
	}
	store.private = true
	read, err := app.DiagnosticCookieReader(store, nil)
	if got := authsta.Details(authsta.Bridge, err); read != nil || got.Stage != authsta.Store || got.Reason != authsta.Rejected {
		t.Fatalf("unexpected private profile result: %+v", got)
	}
}
