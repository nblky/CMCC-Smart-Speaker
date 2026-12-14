// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/eclipse/paho.golang/paho"
	qrcode "github.com/skip2/go-qrcode"
)

// Paho locks the connection for a complete MQTT packet, but writes the
// header and payload separately. Flush them as a single WebSocket message.
type qqPacketConn struct {
	net.Conn
	sync.Mutex
	writer *bufio.Writer
}

func (c *qqPacketConn) Write(b []byte) (int, error) { return c.writer.Write(b) }
func (c *qqPacketConn) Unlock() {
	if c.writer.Flush() != nil {
		c.Conn.Close()
	}
	c.Mutex.Unlock()
}

// The QQ Music app delivers its approval over a per-QR MQTT subscription.
// Only the opaque local flow id and the image are sent to the browser.
type qqAppLogin struct {
	cancel    context.CancelFunc
	done      <-chan struct{}
	events    chan *paho.Publish
	confirmed bool
}

func (qr *qrLogin) startQQApp(ctx context.Context) ([]byte, error) {
	var ticket struct {
		QRCodeID  string
		ExpiresIn int
	}
	err := qqAPI(ctx, "music.login.LoginServer", "CreateQRCode", map[string]any{"tmeAppID": "qqmusic"}, musicAccount{}, &ticket)
	if err != nil {
		return nil, err
	}
	if ticket.QRCodeID == "" || len(ticket.QRCodeID) > 512 || strings.ContainsAny(ticket.QRCodeID, "+#\x00") {
		return nil, errors.New("QQ 音乐 App 二维码无效")
	}
	// The supplied image points to a short URL. Encode its official landing
	// page directly so the app can open it in one navigation.
	link := "https://y.qq.com/m/client/qr_code_login/authorize.html?qrcode_id=" + url.QueryEscape(ticket.QRCodeID)
	image, err := qrcode.Encode(link, qrcode.Medium, 320)
	if err != nil {
		return nil, errors.New("QQ 音乐 App 二维码生成失败")
	}
	if ticket.ExpiresIn > 0 && ticket.ExpiresIn < 120 {
		qr.deadline = time.Now().Add(time.Duration(ticket.ExpiresIn) * time.Second)
	}
	qr.key = ticket.QRCodeID
	for attempt := 0; attempt < 3; attempt++ {
		err = qr.subscribeQQ(ctx)
		if err == nil {
			return image, nil
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	return nil, err
}

func (qr *qrLogin) subscribeQQ(ctx context.Context) error {
	ws, _, err := websocket.Dial(ctx, "wss://mu.y.qq.com/ws/handshake", &websocket.DialOptions{
		Subprotocols: []string{"mqtt"},
		HTTPHeader:   http.Header{"Origin": {"https://y.qq.com"}, "Referer": {"https://y.qq.com/"}},
	})
	if err != nil {
		return errors.New("QQ 音乐扫码通知连接失败，请改用手机 QQ 扫码")
	}
	// The HTTP request ends when the QR is displayed. Keep the connection
	// alive only until cancellation, replacement or expiry of this QR.
	lifetime, cancel := context.WithDeadline(context.Background(), qr.deadline)
	context.AfterFunc(lifetime, func() { ws.CloseNow() })
	app := &qqAppLogin{cancel: cancel, events: make(chan *paho.Publish, 4)}
	topic := "management.qrcode_login/" + qr.key
	stream := websocket.NetConn(lifetime, ws, websocket.MessageBinary)
	ws.SetReadLimit(64 << 10)
	conn := &qqPacketConn{Conn: stream, writer: bufio.NewWriter(stream)}
	client := paho.NewClient(paho.ClientConfig{
		Conn: conn, PacketTimeout: 5 * time.Second,
		OnPublishReceived: []func(paho.PublishReceived) (bool, error){func(m paho.PublishReceived) (bool, error) {
			if m.Packet.Topic != topic || m.Packet.Retain || m.Packet.Properties == nil {
				return false, nil
			}
			select {
			case app.events <- m.Packet:
			case <-lifetime.Done():
			}
			return true, nil
		}},
	})
	limit := uint16(4)
	_, err = client.Connect(ctx, &paho.Connect{
		ClientID:   strconv.FormatInt(time.Now().UnixNano()/100, 10),
		CleanStart: true, KeepAlive: 45,
		Properties: &paho.ConnectProperties{AuthMethod: "pass", ReceiveMaximum: &limit, User: paho.UserProperties{
			{Key: "tmeAppID", Value: "qqmusic"}, {Key: "business", Value: "management"},
			{Key: "hashTag", Value: qr.key}, {Key: "clientTag", Value: "management.user"}, {Key: "userID", Value: qr.key},
		}},
	})
	if err != nil {
		cancel()
		return errors.New("QQ 音乐扫码通知握手失败，请改用手机 QQ 扫码")
	}
	ack, err := client.Subscribe(ctx, &paho.Subscribe{
		Properties:    &paho.SubscribeProperties{User: paho.UserProperties{{Key: "authorization", Value: "tmelogin"}, {Key: "pubsub", Value: "unicast"}}},
		Subscriptions: []paho.SubscribeOptions{{Topic: topic}},
	})
	if err != nil || ack == nil || len(ack.Reasons) != 1 || ack.Reasons[0] >= 128 {
		cancel()
		return errors.New("QQ 音乐扫码通知订阅失败，请改用手机 QQ 扫码")
	}
	app.done = client.Done()
	qr.app = app
	return nil
}

func (app *qqAppLogin) poll(ctx context.Context, id string) (string, musicAccount, error) {
	var empty musicAccount
	for {
		select {
		case msg := <-app.events:
			switch msg.Properties.User.Get("type") {
			case "scanned":
				app.confirmed = true
			case "canceled":
				return "canceled", empty, nil
			case "timeout":
				return "expired", empty, nil
			case "loginFailed":
				return "", empty, errors.New("QQ 音乐 App 未批准登录，请重新扫码")
			case "cookies":
				var notice struct {
					Cookies map[string]struct{ Value string }
				}
				if json.Unmarshal(msg.Payload, &notice) != nil {
					return "", empty, errors.New("QQ 音乐确认消息无效")
				}
				uin, err := strconv.ParseInt(notice.Cookies["qqmusic_uin"].Value, 10, 64)
				token := notice.Cookies["qqmusic_key"].Value
				if err != nil || uin <= 0 || token == "" {
					return "", empty, errors.New("QQ 音乐确认消息缺少授权信息")
				}
				account, err := exchangeQQ(ctx, "music.login.LoginServer", "Login", 6, map[string]any{"musicid": uin, "qrCodeID": id, "token": token})
				return "ok", account, err
			}
		default:
			select {
			case <-app.done:
				return "", empty, errors.New("QQ 音乐扫码通知已断开，请重新扫码")
			default:
			}
			if app.confirmed {
				return "confirm", empty, nil
			}
			return "waiting", empty, nil
		}
	}
}

type qqLoginReply struct {
	Code      int
	MusicID   json.Number
	StringID  string `json:"str_musicid"`
	MusicKey  string
	ExpiredAt json.Number
	Expiry    json.Number `json:"expired_at"`
	LoginType json.Number `json:"login_type"`
}

func exchangeQQ(ctx context.Context, module, method string, loginType int, params map[string]any) (musicAccount, error) {
	var login qqLoginReply
	if err := qqAPI(ctx, module, method, params, musicAccount{LoginType: loginType}, &login); err != nil {
		return musicAccount{}, fmt.Errorf("QQ 音乐账号授权失败（%w）", err)
	}
	return login.account(loginType)
}

func (login qqLoginReply) account(loginType int) (musicAccount, error) {
	if login.Code != 0 {
		return musicAccount{}, fmt.Errorf("QQ 音乐拒绝登录（%d）", login.Code)
	}
	uin, _ := login.MusicID.Int64()
	if uin <= 0 {
		uin, _ = strconv.ParseInt(login.StringID, 10, 64)
	}
	if uin <= 0 || login.MusicKey == "" {
		return musicAccount{}, errors.New("QQ 音乐未返回有效账号")
	}
	expires, _ := login.ExpiredAt.Int64()
	if expires == 0 {
		expires, _ = login.Expiry.Int64()
	}
	if expires > 1e12 {
		expires /= 1000
	}
	if expires > 0 && expires <= time.Now().Unix() {
		return musicAccount{}, errors.New("QQ 音乐授权已过期，请重新扫码")
	}
	if kind, _ := login.LoginType.Int64(); kind > 0 && kind <= 6 {
		loginType = int(kind)
	}
	return musicAccount{Session: login.MusicKey, UIN: uin, Expires: expires, LoginType: loginType}, nil
}
