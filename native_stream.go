package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/bounded"
	"github.com/sh4869221b/niconico-mygo-shared/comment"
)

const watchHost = "www.nicovideo.jp"

type watchData struct {
	Video          struct{ ID, Title, Description string }
	Owner, Channel publisherMetadata
	Tag, Tags      *struct{ Items []struct{ Name string } }
	Client         struct{ WatchTrackID string }
	Media          struct {
		Domand struct {
			Videos, Audios []delivery.Track
			AccessRightKey string
		}
	}
	Comment struct {
		NVComment struct {
			Server, ThreadKey string
			Params            json.RawMessage
		}
	}
}
type nativeSource struct {
	title, playlist string
	delivery        []*http.Cookie
	watch           watchData
}

func streamClient(jar http.CookieJar) *http.Client {
	return &http.Client{Jar: jar, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func streamJSON[T any](ctx context.Context, h *http.Client, target string, payload any, mime string, headers map[string]string, session *http.Cookie) (T, error) {
	res, signedWatch, err := openStreamResponse(ctx, h, target, payload, mime, headers, session)
	if err != nil {
		var zero T
		return zero, err
	}
	data, err := bounded.Read(res.Body, res.ContentLength, streamResponseLimit)
	res.Body.Close()
	if err != nil || len(data) > streamResponseLimit {
		var zero T
		return zero, errStreamRead
	}
	return decodeStreamJSON[T](data, signedWatch)
}

const streamResponseLimit = comment.ResponseLimit

var errStreamRead = errors.New("再生情報を読み取れませんでした")

// The caller reads and closes the body on success.
func openStreamResponse(ctx context.Context, h *http.Client, target string, payload any, mime string, headers map[string]string, session *http.Cookie) (*http.Response, bool, error) {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, false, err
		}
		method, body = http.MethodPost, bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, false, errors.New("再生リクエストを作成できません")
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "ja-JP,ja;q=0.9")
	req.Header.Set("X-Niconico-Language", "ja-jp")
	req.Header.Set("X-Frontend-ID", "6")
	req.Header.Set("X-Frontend-Version", "0")
	req.Header.Set("Referer", home)
	req.Header.Set("Origin", "https://"+watchHost)
	req.Header.Set("User-Agent", "NiconicoDesktopMyGo/native-player")
	if body != nil {
		req.Header.Set("Content-Type", mime)
		req.Header.Set("Origin", "https://"+watchHost)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	// The application session is attached only to these two first-party API
	// calls; never put it in a cookie jar, the decoder, or the comment request.
	sendSession := session != nil && playbackSessionEndpoint(req.URL, method)
	if sendSession {
		req.AddCookie(session)
	}
	// A signed watch request is distinct from delivery authorization and the
	// subsequent CDN requests. Only its 401 is evidence about the login.
	signedWatch := sendSession && method == http.MethodGet
	res, err := h.Do(req)
	if err != nil {
		return nil, false, errors.New("ニコニコと通信できませんでした")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		if signedWatch && res.StatusCode == http.StatusUnauthorized {
			return nil, false, errSignIn
		}
		return nil, false, fmt.Errorf("ニコニコがリクエストを拒否しました (HTTP %d)", res.StatusCode)
	}
	return res, signedWatch, nil
}

var errInvalidStreamJSON = errors.New("ニコニコから有効な再生情報が得られませんでした")

type streamEnvelope[T any] struct {
	Meta struct{ Status int }
	Data T
}

func decodeStreamJSON[T any](data []byte, signedWatch bool) (T, error) {
	var out streamEnvelope[T]
	if err := json.Unmarshal(data, &out); err != nil {
		var zero T
		return zero, errInvalidStreamJSON
	}
	return out.result(signedWatch)
}

func (out *streamEnvelope[T]) result(signedWatch bool) (T, error) {
	var zero T
	if signedWatch && out.Meta.Status == http.StatusUnauthorized {
		return zero, errSignIn
	}
	if out.Meta.Status < 200 || out.Meta.Status >= 300 {
		return zero, errInvalidStreamJSON
	}
	return out.Data, nil
}
func playbackSessionEndpoint(u *url.URL, method string) bool {
	if u == nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	if u.Host == watchHost && method == http.MethodGet {
		id, ok := strings.CutPrefix(u.Path, "/api/watch/v3/")
		return ok && watchSegment.MatchString(id)
	}
	if u.Host == apiHost && method == http.MethodPost {
		id, ok := strings.CutPrefix(u.Path, "/v1/watch/")
		id, ok2 := strings.CutSuffix(id, "/access-rights/hls")
		return ok && ok2 && watchSegment.MatchString(id)
	}
	return false
}

// The decoder only receives the local relay URL. The relay retains its
// own delivery cookies for the lifetime of the playback context.
type nativeOpening struct {
	local, title string
	relay        *hlsRelay
	watch        watchData
}

func prepareNativeSource(ctx context.Context, id string, session *http.Cookie, quality delivery.Quality) (nativeOpening, error) {
	request, cancel := context.WithTimeout(ctx, 25*time.Second)
	source, err := nativeStreamQuality(request, id, session, quality)
	cancel()
	opened := nativeOpening{watch: source.watch, title: source.title}
	if err != nil {
		return opened, err
	}
	if err := ctx.Err(); err != nil {
		return opened, err
	}
	opened.local, opened.relay, err = startHLS(ctx, source)
	if err != nil {
		return opened, errors.New("配信のローカル中継を開始できませんでした。")
	}
	return opened, nil
}

func nativeStream(ctx context.Context, id string, session *http.Cookie) (nativeSource, error) {
	return nativeStreamQuality(ctx, id, session, delivery.Auto)
}

func nativeStreamQuality(ctx context.Context, id string, session *http.Cookie, quality delivery.Quality) (nativeSource, error) {
	var result nativeSource
	if !watchSegment.MatchString(id) {
		return result, errors.New("無効な動画IDです")
	}
	jar, _ := cookiejar.New(nil)
	h := streamClient(jar)
	variant := "v3_guest"
	if session != nil {
		variant = "v3"
	}
	q := url.Values{"actionTrackId": {"AAAAAAAAAA_" + strconv.FormatInt(time.Now().UnixMilli(), 10)}}
	w, err := streamJSON[watchData](ctx, h, home+"api/watch/"+variant+"/"+id+"?"+q.Encode(), nil, "", nil, session)
	if err != nil {
		return result, fmt.Errorf("動画情報の取得に失敗しました。 %w", err)
	}
	m := w.Media.Domand
	outputs := delivery.Outputs(m.Videos, m.Audios, quality)
	if len(outputs) == 0 || m.AccessRightKey == "" || w.Client.WatchTrackID == "" {
		return result, errors.New("独自プレーヤーで利用できる配信がありません")
	}
	q.Set("actionTrackId", w.Client.WatchTrackID)
	stream, err := streamJSON[struct{ ContentURL string }](ctx, h, "https://"+apiHost+"/v1/watch/"+id+"/access-rights/hls?"+q.Encode(),
		map[string]any{"outputs": outputs}, "application/json", map[string]string{"X-Access-Right-Key": m.AccessRightKey, "X-Request-With": "https://" + watchHost}, session)
	if err != nil {
		return result, fmt.Errorf("HLS 配信許可の取得に失敗しました。 %w", err)
	}
	u, err := url.Parse(stream.ContentURL)
	if err != nil || !delivery.Allowed(u) || u.Host != delivery.Host {
		return result, errors.New("未対応の配信アドレスです")
	}
	for _, c := range jar.Cookies(u) {
		if c.Name == "domand_bid" && c.Value != "" && c.Valid() == nil {
			result.delivery = append(result.delivery, c)
		}
	}
	if len(result.delivery) == 0 {
		return result, errors.New("再生用の配信許可を取得できませんでした")
	}
	result.title, result.playlist, result.watch = w.Video.Title, u.String(), w
	return result, nil
}

func nativeComments(ctx context.Context, w watchData) ([]timedComment, error) {
	n := w.Comment.NVComment
	u, err := url.Parse(n.Server)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") ||
		(u.Host != "public.nvcomment.nicovideo.jp" && u.Host != "nvcomment.nicovideo.jp" && u.Host != "nv-comment.nicovideo.jp") ||
		len(n.Params) == 0 || n.ThreadKey == "" {
		return nil, errors.New("コメント配信の情報がありません")
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(n.Params, &params); err != nil || params == nil {
		return nil, errors.New("コメント設定を読み取れませんでした")
	}
	params["language"] = json.RawMessage(`"ja-jp"`)
	u.Path = "/v1/threads"
	payload := map[string]any{"params": params, "threadKey": n.ThreadKey, "additionals": map[string]any{}}
	res, _, err := openStreamResponse(ctx, streamClient(nil), u.String(), payload,
		"text/plain;charset=UTF-8", map[string]string{"X-Client-Os-Type": "others"}, nil)
	if err != nil {
		return nil, err
	}
	response, err := readCommentBlocks(res.Body, res.ContentLength)
	res.Body.Close()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := response.decode(w.Video.ID)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sortCommentRows(out)
	return out, nil
}
