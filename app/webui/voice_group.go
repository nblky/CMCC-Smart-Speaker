// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"
)

type voiceGroup struct {
	Coordinator string `json:"coordinator"`
	Leader      bool   `json:"leader"`
	Key         string `json:"key"`
	box         cipher.AEAD
}

type voiceRequest struct {
	Op       string
	Quality  int          `json:",omitempty"`
	Slot     int          `json:",omitempty"`
	Template *voiceVector `json:",omitempty"`
	Lease    string       `json:",omitempty"`
	Revision uint64       `json:",omitempty"`
}

type voiceReply struct {
	OK       bool
	Profiles *voiceProfiles `json:",omitempty"`
}

// One authority serializes changes and grants only one response per window.
type voiceAuthority struct {
	sync.Mutex
	data       voiceProfiles
	persist    func(voiceProfiles) error
	best       int
	winner     chan bool
	quietUntil time.Time
	lease      string
	expires    time.Time
}

func (a *voiceAuthority) vote(score int) bool {
	a.Lock()
	now := time.Now()
	if now.Before(a.expires) || now.Before(a.quietUntil) || (a.winner != nil && score <= a.best) {
		a.Unlock()
		return false
	}
	if a.winner != nil {
		a.winner <- false
	} else {
		time.AfterFunc(210*time.Millisecond, func() {
			a.Lock()
			defer a.Unlock()
			a.winner <- !time.Now().Before(a.expires)
			a.winner = nil
			a.quietUntil = time.Now().Add(720 * time.Millisecond)
		})
	}
	ch := make(chan bool, 1)
	a.winner, a.best = ch, score
	a.Unlock()
	return <-ch
}

func (a *voiceAuthority) handle(q voiceRequest) voiceReply {
	if q.Op == "vote" {
		return voiceReply{OK: a.vote(q.Quality)}
	}
	a.Lock()
	defer a.Unlock()
	switch q.Op {
	case "pull":
		if q.Revision == a.data.Revision {
			return voiceReply{OK: true}
		}
	case "reserve":
		if len(q.Lease) != 32 || time.Now().Before(a.expires) {
			return voiceReply{}
		}
		a.lease, a.expires = q.Lease, time.Now().Add(95*time.Second)
		return voiceReply{OK: true}
	case "release":
		if q.Lease == a.lease {
			a.lease, a.expires = "", time.Time{}
		}
		return voiceReply{OK: true}
	case "save", "delete":
		if q.Slot < 1 || q.Slot > 8 || q.Lease == "" || q.Lease != a.lease || !time.Now().Before(a.expires) {
			return voiceReply{}
		}
		next := a.data
		var v voiceVector
		if q.Op == "save" {
			if q.Template == nil {
				return voiceReply{}
			}
			v = *q.Template
			if !v.normalize() {
				return voiceReply{}
			}
		}
		next.Slots[q.Slot-1] = v
		// A device joining another family can have the same slot count and
		// sequence number. Use an independent random version per mutation.
		if err := binary.Read(rand.Reader, binary.LittleEndian, &next.Revision); err != nil || next.Revision == 0 {
			return voiceReply{}
		}
		if a.persist(next) != nil {
			return voiceReply{}
		}
		a.data = next
		a.expires, a.lease = time.Time{}, ""
	default:
		return voiceReply{}
	}
	snapshot := a.data
	return voiceReply{OK: true, Profiles: &snapshot}
}

func loadVoiceGroup(path string) (*voiceGroup, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var g voiceGroup
	if err = json.Unmarshal(raw, &g); err != nil {
		return nil, err
	}
	ip, err := netip.ParseAddr(g.Coordinator)
	key, e := hex.DecodeString(g.Key)
	if err != nil || !ip.Is4() || !ip.IsPrivate() || e != nil || len(key) != 32 {
		return nil, errors.New("invalid voice group")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g.box, err = cipher.NewGCM(block)
	g.Key = ""
	return &g, err
}

// Both peers supply fresh random challenges so captured records cannot be
// replayed on a later connection. No microphone data is part of this protocol.
func (g *voiceGroup) send(c net.Conn, aad []byte, msg any) bool {
	raw, err := json.Marshal(msg)
	if err != nil || len(raw) > 48000 {
		return false
	}
	nonce := make([]byte, g.box.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return false
	}
	body := g.box.Seal(nonce, nonce, raw, aad)
	packet := binary.BigEndian.AppendUint16(nil, uint16(len(body)))
	_, err = c.Write(append(packet, body...))
	return err == nil
}

func (g *voiceGroup) receive(c net.Conn, aad []byte, msg any) bool {
	var size uint16
	if binary.Read(c, binary.BigEndian, &size) != nil || int(size) < g.box.NonceSize()+g.box.Overhead() {
		return false
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(c, body); err != nil {
		return false
	}
	n := g.box.NonceSize()
	raw, err := g.box.Open(nil, body[:n], body[n:], aad)
	return err == nil && json.Unmarshal(raw, msg) == nil
}

func (g *voiceGroup) call(q voiceRequest) voiceReply {
	c, err := net.DialTimeout("tcp4", net.JoinHostPort(g.Coordinator, "16054"), 140*time.Millisecond)
	if err != nil {
		return voiceReply{}
	}
	return g.request(c, q)
}

func (g *voiceGroup) request(c net.Conn, q voiceRequest) voiceReply {
	defer c.Close()
	c.SetDeadline(time.Now().Add(470 * time.Millisecond))
	var token [33]byte
	if _, err := io.ReadFull(c, token[:16]); err != nil {
		return voiceReply{}
	}
	if _, err := rand.Read(token[16:32]); err != nil {
		return voiceReply{}
	}
	if _, err := c.Write(token[16:32]); err != nil || !g.send(c, token[:], q) {
		return voiceReply{}
	}
	token[32] = 1
	var result voiceReply
	if !g.receive(c, token[:], &result) {
		return voiceReply{}
	}
	return result
}

func (g *voiceGroup) serve(c net.Conn, a *voiceAuthority) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	var token [33]byte
	if _, err := rand.Read(token[:16]); err != nil {
		return
	}
	if _, err := c.Write(token[:16]); err != nil {
		return
	}
	if _, err := io.ReadFull(c, token[16:32]); err != nil {
		return
	}
	var q voiceRequest
	if !g.receive(c, token[:], &q) {
		return
	}
	token[32] = 1
	g.send(c, token[:], a.handle(q))
}

func (g *voiceGroup) listen(a *voiceAuthority) {
	slots := make(chan struct{}, 16)
	for {
		l, err := net.Listen("tcp4", net.JoinHostPort(g.Coordinator, "16054"))
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		for {
			c, err := l.Accept()
			if err != nil {
				break
			}
			select {
			case slots <- struct{}{}:
				go func() { defer func() { <-slots }(); g.serve(c, a) }()
			default:
				c.Close()
			}
		}
		l.Close()
	}
}
