// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

type musicAccount struct {
	Session   string `json:"session,omitempty"`
	UIN       int64  `json:"uin,omitempty"`
	Expires   int64  `json:"expires,omitempty"`
	LoginType int    `json:"loginType,omitempty"`
}
type qrLogin struct {
	id, key  string
	deadline time.Time
	app      *qqAppLogin
	qqClient *http.Client
}
type loginFlow struct {
	sync.Mutex
	qrLogin
}

var cloudLogins = map[string]*loginFlow{"netease": {}, "qq": {}}

type artistName struct{ Name string }

func artistNames(artists []artistName) string {
	names := make([]string, 0, len(artists))
	for _, a := range artists {
		names = append(names, a.Name)
	}
	return strings.Join(names, " / ")
}

func searchMusic(ctx context.Context, provider, q string) ([]musicItem, error) {
	rows := []musicItem{}
	if provider == "netease" {
		var r struct {
			Code   int
			Result struct {
				Songs []struct {
					ID       int64
					Name     string
					Duration int
					Artists  []artistName
				}
			}
		}
		err := platformJSON(ctx, "https://music.163.com/api/search/get/web?type=1&offset=0&limit=30&s="+url.QueryEscape(q), &r)
		if err != nil {
			return nil, err
		}
		if r.Code != 200 {
			return nil, fmt.Errorf("网易云搜索失败 (%d)", r.Code)
		}
		for _, s := range r.Result.Songs {
			rows = append(rows, musicItem{ID: strconv.FormatInt(s.ID, 10), Title: s.Name, Duration: s.Duration / 1000, Artist: artistNames(s.Artists)})
		}
		return rows, nil
	}
	var r struct {
		Code int
		Data struct {
			Song struct {
				List []struct {
					Songmid, Songname string
					Interval          int
					Singer            []artistName
				}
			}
		}
	}
	err := platformJSON(ctx, "https://c.y.qq.com/soso/fcgi-bin/client_search_cp?format=json&n=30&p=1&w="+url.QueryEscape(q), &r)
	if err != nil {
		return nil, err
	}
	if r.Code != 0 {
		return nil, fmt.Errorf("QQ 音乐搜索失败 (%d)", r.Code)
	}
	for _, s := range r.Data.Song.List {
		rows = append(rows, musicItem{ID: s.Songmid, Title: s.Songname, Artist: artistNames(s.Singer), Duration: s.Interval})
	}
	return rows, nil
}

func qqAPI(ctx context.Context, module, method string, params map[string]any, a musicAccount, out any) error {
	comm := map[string]any{"ct": 24, "cv": 0, "format": "json", "uin": a.UIN}
	if method == "CreateQRCode" {
		comm["ct"] = 23
	} else if a.LoginType != 0 {
		comm["tmeLoginType"] = a.LoginType
	} else {
		comm["tmeLoginType"] = 2
	}
	var cookies []*http.Cookie
	if a.Session != "" {
		comm["authst"] = a.Session
		cookies = []*http.Cookie{{Name: "uin", Value: strconv.FormatInt(a.UIN, 10)}, {Name: "qqmusic_key", Value: a.Session}, {Name: "qm_keyst", Value: a.Session}}
	}
	payload, err := json.Marshal(map[string]any{"comm": comm, "req_0": map[string]any{"module": module, "method": method, "param": params}})
	if err != nil {
		return err
	}
	b, _, err := platformRequest(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", payload, "application/json", cookies...)
	if err != nil {
		return err
	}
	var reply struct {
		Code int
		Req  struct {
			Code int
			Data json.RawMessage
		} `json:"req_0"`
	}
	if json.Unmarshal(b, &reply) != nil {
		return errors.New("QQ 音乐响应格式异常")
	}
	if reply.Code != 0 || reply.Req.Code != 0 {
		return fmt.Errorf("QQ 音乐接口请求失败 (%d/%d)", reply.Code, reply.Req.Code)
	}
	if json.Unmarshal(reply.Req.Data, out) != nil {
		return fmt.Errorf("QQ 音乐 %s 返回数据无效", method)
	}
	return nil
}

func resolveMusic(ctx context.Context, provider, id string) (string, error) {
	a := readMusicAccount(provider)
	var link string
	if provider == "netease" {
		var result struct {
			Code int
			Data []struct{ URL string }
		}
		var cookies []*http.Cookie
		if a.Session != "" {
			cookies = append(cookies, &http.Cookie{Name: "MUSIC_U", Value: a.Session})
		}
		err := platformJSON(ctx, "https://music.163.com/api/song/enhance/player/url?br=128000&ids="+url.QueryEscape("["+id+"]"), &result, cookies...)
		if err != nil {
			return "", err
		}
		if result.Code == 200 && len(result.Data) > 0 {
			link = result.Data[0].URL
		}
	} else if provider == "qq" {
		guid := strconv.FormatInt(time.Now().UnixNano()%10000000000, 10)
		var result struct {
			Sip        []string
			MidURLInfo []struct{ Purl string }
		}
		params := map[string]any{"guid": guid, "songmid": []string{id}, "songtype": []int{0}, "uin": strconv.FormatInt(a.UIN, 10), "loginflag": 1, "platform": "20"}
		err := qqAPI(ctx, "vkey.GetVkeyServer", "CgiGetVkey", params, a, &result)
		if err != nil {
			return "", err
		}
		if len(result.MidURLInfo) > 0 && result.MidURLInfo[0].Purl != "" {
			base := "https://isure.stream.qqmusic.qq.com/"
			if len(result.Sip) > 0 {
				base = result.Sip[0]
			}
			link = base + result.MidURLInfo[0].Purl
		}
	}
	if link == "" {
		return "", errors.New("平台未授权播放这首歌，请检查登录和曲目权限")
	}
	u, err := url.Parse(link)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || !(strings.HasSuffix(u.Host, ".music.126.net") || strings.HasSuffix(u.Host, ".qq.com") || strings.HasSuffix(u.Host, ".qqmusic.cn")) {
		return "", errors.New("平台返回的音频地址不可用")
	}
	u.Scheme = "https"
	return u.String(), nil
}

func readMusicAccount(provider string) musicAccount {
	var a musicAccount
	if cloudLogins[provider] == nil {
		return a
	}
	b, err := os.ReadFile(filepath.Join(configDir, "music-"+provider+".json"))
	if err == nil {
		_ = json.Unmarshal(b, &a)
	}
	if a.Expires > 0 && time.Now().Unix() >= a.Expires {
		return musicAccount{}
	}
	return a
}

func musicSignedIn(provider string) bool { return readMusicAccount(provider).Session != "" }

// Only contact the platform hosts below. Do not forward a login cookie or
// follow an OAuth redirect into the web UI.
var platformClient = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func platformRequest(ctx context.Context, link string, body []byte, contentType string, cookies ...*http.Cookie) ([]byte, *http.Response, error) {
	return doPlatformRequest(ctx, platformClient, link, body, contentType, cookies...)
}

func doPlatformRequest(ctx context.Context, client *http.Client, link string, body []byte, contentType string, cookies ...*http.Cookie) ([]byte, *http.Response, error) {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, link, bytes.NewReader(body))
	if err != nil {
		return nil, nil, errors.New("音乐请求参数无效")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36")
	switch req.URL.Host {
	case "music.163.com":
		req.Header.Set("Referer", "https://music.163.com/")
	case "ssl.ptlogin2.qq.com", "ssl.ptlogin2.graph.qq.com":
		req.Header.Set("Referer", "https://xui.ptlogin2.qq.com/")
	case "graph.qq.com":
		req.Header.Set("Referer", "https://graph.qq.com/oauth2.0/show")
	default:
		req.Header.Set("Referer", "https://y.qq.com/")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, errors.New("无法连接音乐平台，请检查网络和系统时间")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("音乐平台返回 HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, nil, errors.New("音乐平台响应中断")
	}
	return b, resp, nil
}

func platformJSON(ctx context.Context, link string, dest any, cookies ...*http.Cookie) error {
	data, _, err := platformRequest(ctx, link, nil, "", cookies...)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dest) != nil {
		return errors.New("音乐平台返回异常，请稍后再试")
	}
	return nil
}

func (flow *loginFlow) clear() {
	if flow.app != nil {
		flow.app.cancel()
	}
	flow.qrLogin = qrLogin{}
}

func startMusicLogin(ctx context.Context, provider, method string) (any, error) {
	flow := cloudLogins[provider]
	if flow == nil || (method != "" && !(provider == "qq" && method == "app")) {
		return nil, errors.New("未知扫码方式")
	}
	flow.Lock()
	defer flow.Unlock()
	flow.clear()
	qr := qrLogin{id: randomID(), deadline: time.Now().Add(2 * time.Minute)}
	var png []byte
	var err error
	if method == "app" {
		png, err = qr.startQQApp(ctx)
	} else {
		qr.key, png, err = qr.newMusicQR(ctx, provider)
	}
	if err != nil {
		return nil, err
	}
	flow.qrLogin = qr
	return map[string]string{"id": flow.id, "image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}, nil
}

func musicLogin(ctx context.Context, action, provider, id string) (any, error) {
	flow := cloudLogins[provider]
	if flow == nil {
		return nil, errors.New("未知平台")
	}
	flow.Lock()
	defer flow.Unlock()
	file := "music-" + provider + ".json"
	if action == "logout" {
		flow.clear()
		if err := saveSetting(file, []byte("{}")); err != nil {
			return nil, err
		}
		stopMusicSource(provider)
		return true, nil
	}
	if flow.id == "" || flow.id != id {
		return "expired", nil
	}
	if action == "cancel" || time.Now().After(flow.deadline) {
		flow.clear()
		return "expired", nil
	}
	var a musicAccount
	var status string
	var err error
	if flow.app != nil {
		status, a, err = flow.app.poll(ctx, flow.key)
	} else if provider == "qq" {
		status, a, err = flow.checkQQ(ctx)
	} else {
		status, a, err = checkNetease(ctx, flow.key)
	}
	if status != "waiting" && status != "confirm" {
		flow.clear()
	}
	if err != nil {
		return nil, err
	}
	if status != "ok" {
		return status, nil
	}
	if a.Session == "" {
		return nil, errors.New("平台未完成授权，请重新扫码")
	}
	b, err := json.Marshal(a)
	if err == nil {
		err = saveSetting(file, b)
	}
	if err != nil {
		return nil, errors.New("已授权，设备保存登录信息失败")
	}
	return status, nil
}

func (qr *qrLogin) newMusicQR(ctx context.Context, provider string) (string, []byte, error) {
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if provider == "netease" {
		var r struct {
			Code   int
			Unikey string
		}
		err := platformJSON(ctx, "https://music.163.com/api/login/qrcode/unikey?type=1&timestamp="+stamp, &r)
		if err != nil {
			return "", nil, err
		}
		if r.Code != 200 || r.Unikey == "" {
			return "", nil, errors.New("网易云音乐二维码不可用")
		}
		img, err := qrcode.Encode("https://music.163.com/login?codekey="+url.QueryEscape(r.Unikey), qrcode.Medium, 256)
		return r.Unikey, img, err
	}
	// Keep the whole PTLogin flow in one browser-like session. The jar is
	// scoped to this QR and never shared with the Music API or another login.
	client := *platformClient
	client.Jar, _ = cookiejar.New(nil)
	qr.qqClient = &client
	data, resp, err := doPlatformRequest(ctx, qr.qqClient, "https://ssl.ptlogin2.qq.com/ptqrshow?appid=716027609&e=2&l=M&s=3&d=72&v=4&daid=383&pt_3rd_aid=100497308&t=0."+stamp, nil, "")
	if err != nil {
		return "", nil, err
	}
	for _, c := range resp.Cookies() {
		if c.Name == "qrsig" && c.Value != "" && bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			return c.Value, data, nil
		}
	}
	return "", nil, errors.New("QQ 音乐二维码不可用")
}

func checkNetease(ctx context.Context, key string) (string, musicAccount, error) {
	var a musicAccount
	data, resp, err := platformRequest(ctx, "https://music.163.com/api/login/qrcode/client/login?type=1&key="+url.QueryEscape(key)+"&timestamp="+strconv.FormatInt(time.Now().UnixMilli(), 10), nil, "")
	if err != nil {
		return "", a, err
	}
	var r struct{ Code int }
	if json.Unmarshal(data, &r) != nil {
		return "", a, errors.New("网易云音乐响应无效")
	}
	switch r.Code {
	case 800:
		return "expired", a, nil
	case 801:
		return "waiting", a, nil
	case 802:
		return "confirm", a, nil
	case 803:
		for _, c := range resp.Cookies() {
			if c.Name == "MUSIC_U" {
				a.Session = c.Value
				if !c.Expires.IsZero() {
					a.Expires = c.Expires.Unix()
				}
			}
		}
		return "ok", a, nil
	}
	return "", a, fmt.Errorf("网易云授权失败 (%d)", r.Code)
}

func qqHash(value string, seed uint32) string {
	for i := 0; i < len(value); i++ {
		seed = seed*33 + uint32(value[i])
	}
	return strconv.FormatUint(uint64(seed&0x7fffffff), 10)
}

var qqCallback = regexp.MustCompile(`^ptuiCB\(\s*'([0-9]+)',\s*'[^']*',\s*'([^']*)'`)

func (qr *qrLogin) checkQQ(ctx context.Context) (string, musicAccount, error) {
	var a musicAccount
	key := qr.key
	link := "https://ssl.ptlogin2.qq.com/ptqrlogin?u1=https%3A%2F%2Fgraph.qq.com%2Foauth2.0%2Flogin_jump&ptredirect=0&h=1&t=1&g=1&from_ui=1&ptlang=2052&js_ver=20102616&js_type=1&pt_uistyle=40&aid=716027609&daid=383&pt_3rd_aid=100497308&has_onekey=1&ptqrtoken=" + qqHash(key, 0) + "&action=0-0-" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	b, _, err := doPlatformRequest(ctx, qr.qqClient, link, nil, "")
	if err != nil {
		return "", a, err
	}
	parts := qqCallback.FindStringSubmatch(strings.TrimSpace(string(b)))
	if len(parts) != 3 {
		return "", a, errors.New("QQ 授权响应无效")
	}
	switch parts[1] {
	case "65":
		return "expired", a, nil
	case "68":
		return "canceled", a, nil
	case "66":
		return "waiting", a, nil
	case "67":
		return "confirm", a, nil
	case "0":
		a, err = qr.authorizeQQ(ctx, parts[2])
		return "ok", a, err
	}
	return "", a, errors.New("QQ 授权失败 (" + parts[1] + ")")
}

func qqCheckURL(callback string) (string, error) {
	callback = strings.NewReplacer(`\/`, `/`, `\x26`, `&`, `\u0026`, `&`, `\x3d`, `=`).Replace(callback)
	u, err := url.Parse(callback)
	if err != nil || u.Host != "ssl.ptlogin2.graph.qq.com" || u.EscapedPath() != "/check_sig" || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return "", errors.New("QQ 授权回调无效")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["uin"]) != 1 || len(q["ptsigx"]) != 1 {
		return "", errors.New("手机 QQ 授权参数无效")
	}
	uin, err := strconv.ParseUint(q.Get("uin"), 10, 64)
	if err != nil || uin == 0 || q.Get("ptsigx") == "" {
		return "", errors.New("手机 QQ 未返回完整的授权参数")
	}
	// Check the intended application and return URL without rebuilding QQ's
	// signed query. The platform can change the other fields per login.
	for name, want := range map[string]string{
		"s_url": "https://graph.qq.com/oauth2.0/login_jump", "aid": "716027609", "pt_3rd_aid": "100497308",
	} {
		if values, ok := q[name]; ok && (len(values) != 1 || values[0] != want) {
			return "", errors.New("手机 QQ 授权回调目标不匹配")
		}
	}
	return callback, nil
}

func (qr *qrLogin) authorizeQQ(ctx context.Context, callback string) (musicAccount, error) {
	var a musicAccount
	check, err := qqCheckURL(callback)
	if err != nil {
		return a, err
	}
	_, resp, err := doPlatformRequest(ctx, qr.qqClient, check, nil, "")
	if err != nil {
		return a, err
	}
	const authorize = "https://graph.qq.com/oauth2.0/authorize"
	target, _ := url.Parse(authorize)
	var key string
	for _, c := range qr.qqClient.Jar.Cookies(target) {
		if c.Name == "p_skey" && c.Value != "" {
			key = c.Value
			break
		}
	}
	if key == "" {
		return a, fmt.Errorf("手机 QQ 已确认，获取授权会话失败（check_sig HTTP %d）", resp.StatusCode)
	}
	state := randomID()
	form := url.Values{
		"response_type": {"code"}, "client_id": {"100497308"},
		"redirect_uri": {"https://y.qq.com/portal/wx_redirect.html?login_type=1&surl=https://y.qq.com/"},
		"scope":        {"get_user_info"}, "state": {state}, "from_ptlogin": {"1"},
		"update_auth": {"1"}, "src": {"1"}, "switch": {""}, "ui": {randomID()},
		"g_tk": {qqHash(key, 5381)}, "auth_time": {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	_, resp, err = doPlatformRequest(ctx, qr.qqClient, authorize, []byte(form.Encode()), "application/x-www-form-urlencoded")
	if err != nil {
		return a, err
	}
	redirect, err := resp.Location()
	if err != nil || redirect.Scheme != "https" || redirect.Host != "y.qq.com" || redirect.User != nil || redirect.Path != "/portal/wx_redirect.html" {
		return a, errors.New("手机 QQ 授权跳转失败，请改用 QQ 音乐 App 扫码")
	}
	if redirect.Query().Get("state") != state || redirect.Query().Get("code") == "" {
		return a, errors.New("手机 QQ 授权码校验失败，请重新扫码")
	}
	return exchangeQQ(ctx, "QQConnectLogin.LoginServer", "QQLogin", 2, map[string]any{"code": redirect.Query().Get("code")})
}
