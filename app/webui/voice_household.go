// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const householdSocket = "/run/cmcc-household.sock"
const householdClient = "/run/cmcc-ha/household.sock"

type household struct {
	send                     func(string)
	exchange                 func(voiceRequest) voiceReply
	profiles                 voiceProfiles
	session                  *voiceEnrollment
	status                   string
	grouped, replica, online bool
	running, calibrating     bool
	publishedInit            bool
	lastPublished            bool
	completed                chan voiceResult
	syncAt                   time.Time
}

type voiceResult struct {
	enrollment *voiceEnrollment
	key        string
	v          voiceVector
	err        error
}

func (h *household) progress(s string) {
	h.status = s
	h.send("status " + s)
}

func (h *household) finish(s string) {
	if h.session != nil && h.session.lease != "" {
		h.exchange(voiceRequest{Op: "release", Lease: h.session.lease})
	}
	h.session = nil
	h.status = s
	h.publishEnabled()
	h.send("done " + s)
}

func (h *household) shouldEnableRecognition() bool {
	if h.online && h.profiles.count() != 0 {
		return true
	}
	return model == "CMCC-S1" && (voicePrint.hasActivePolicy() || voicePrint.isCapturing())
}

func (h *household) publishEnabled() {
	want := h.shouldEnableRecognition()
	h.publishedInit = true
	h.lastPublished = want
	if want {
		h.send("profiles 1")
	} else {
		h.send("profiles 0")
	}
}

func (h *household) apply(p *voiceProfiles) bool {
	if p == nil {
		return false
	}
	if h.replica && storeVoiceProfiles(*p) != nil {
		return false
	}
	h.profiles = *p
	return true
}

func (h *household) tick(now time.Time) {
	if h.session != nil && !now.Before(h.session.deadline) {
		h.finish("已超时，请重新开始")
	}
	if !h.publishedInit || h.shouldEnableRecognition() != h.lastPublished {
		h.publishEnabled()
	}
	if !h.grouped || now.Before(h.syncAt) {
		return
	}
	h.syncAt = now.Add(15 * time.Second)
	r := h.exchange(voiceRequest{Op: "pull", Revision: h.profiles.Revision})
	h.online = r.OK && (r.Profiles == nil || h.apply(r.Profiles))
	h.publishEnabled()
	if h.session == nil {
		if !h.online {
			h.progress("家庭组同步失败")
		} else {
			h.progress(fmt.Sprintf("家庭组已同步，已录入 %d/8 人", h.profiles.count()))
		}
	}
}

func (h *household) commit(v *voiceVector) {
	e := h.session
	op, msg := "save", "已录入"
	if e.remove {
		op, msg = "delete", "已删除"
	}
	r := h.exchange(voiceRequest{Op: op, Slot: e.slot, Lease: e.lease, Template: v})
	if !r.OK || !h.apply(r.Profiles) {
		h.finish("提交未确认，请检查存储和家庭组连接")
		return
	}
	e.lease = ""
	h.finish(fmt.Sprintf("成员%d%s，已录入 %d/8 人", e.slot, msg, h.profiles.count()))
}

func (h *household) result(r voiceResult) {
	h.running = false
	if r.enrollment == nil {
		if r.err == nil && h.session == nil && h.online {
			h.send("speaker " + r.key + " " + h.profiles.identify(r.v))
		}
		return
	}
	e := h.session
	if e != r.enrollment || !time.Now().Before(e.deadline) {
		return
	}
	if r.err != nil {
		h.progress("有效人声不足，请重说")
		return
	}
	mean, ok := e.add(r.v)
	if !ok {
		h.progress(fmt.Sprintf("声音不一致，已收 %d/3，请重说", len(e.samples)))
		return
	}
	if len(e.samples) == 3 {
		h.commit(&mean)
		return
	}
	h.progress(fmt.Sprintf("成员%d：%d/3，请再说和苗 和苗", e.slot, len(e.samples)))
}

func (h *household) detect(key string, pcm []byte, training bool) {
	e := h.session
	if training && (e == nil || e.lease == "" || e.remove) {
		return
	}
	quality, usable := wakeQuality(pcm)
	if !training {
		if e != nil || h.calibrating || (h.grouped && !h.exchange(voiceRequest{Op: "vote", Quality: quality}).OK) {
			h.send("no " + key)
			return
		}
		if model == "CMCC-S1" && voicePrint.isCapturing() {
			h.send("no " + key)
			return
		}
		if model == "CMCC-S1" && voicePrint.hasActivePolicy() {
			var verdict voiceprintVerdict
			if len(pcm) >= 6400 {
				verdict = voicePrint.VerifyPCM(pcm, 2, "ha-wake")
			} else {
				verdict = voicePrint.VerifyWakeStage(2, "ha-wake")
			}
			if !verdict.Allowed {
				log.Printf("HA wake rejected by voiceprint: %s (score=%.3f, ms=%d)", verdict.Reason, verdict.Score, verdict.LatencyMs)
				h.send("no " + key)
				voicePrint.TriggerRejectFeedback()
				return
			}
			log.Printf("HA wake allowed by voiceprint: member=%q matched=%v (score=%.3f, ms=%d)", verdict.MemberName, verdict.Matched, verdict.Score, verdict.LatencyMs)
			h.send("yes " + key)
			if verdict.Active {
				label := "未注册访客"
				if verdict.Matched && verdict.MemberName != "" {
					label = verdict.MemberName
				}
				h.send("speaker " + key + " " + label)
			}
			return
		}
		h.send("yes " + key)
		if !h.online || h.profiles.count() == 0 {
			return
		}
	}
	if h.running || !usable {
		if training {
			h.progress(fmt.Sprintf("已收 %d/3，请稍等后靠近重说", len(e.samples)))
		}
		return
	}
	h.running = true
	if training {
		h.progress(fmt.Sprintf("正在处理第 %d 句", len(e.samples)+1))
	}
	go func(audio []byte) {
		v, err := extractVoice(audio)
		clear(audio)
		h.completed <- voiceResult{e, key, v, err}
	}(bytes.Clone(pcm))
}

func (h *household) command(packet []byte) {
	header, pcm, _ := bytes.Cut(packet, []byte{'\n'})
	op, arg, _ := strings.Cut(string(header), " ")
	switch op {
	case "wake", "sample":
		h.detect(arg, pcm, op == "sample")
	case "status":
		h.publishEnabled()
		h.send("status " + h.status)
	case "cancel":
		h.finish("已取消")
	case "enroll", "delete":
		slot, err := strconv.Atoi(arg)
		if err != nil || slot < 1 || slot > 8 || h.session != nil || h.calibrating {
			h.finish("请稍后重试")
			return
		}
		if storageUnavailable || configDir == runtimeDir {
			h.finish("未挂载持久存储")
			return
		}
		h.session = &voiceEnrollment{slot: slot, remove: op == "delete", deadline: time.Now().Add(30 * time.Second)}
		action := "录入"
		if h.session.remove {
			action = "删除"
		}
		h.progress(fmt.Sprintf("%s成员%d：30 秒内短按音箱电话键确认", action, slot))
	case "confirm":
		e := h.session
		if e == nil || e.lease != "" || !time.Now().Before(e.deadline) {
			return
		}
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			h.finish("确认失败")
			return
		}
		e.lease = hex.EncodeToString(id[:])
		if !h.exchange(voiceRequest{Op: "reserve", Lease: e.lease}).OK {
			h.finish("家庭组忙或不可用")
			return
		}
		e.deadline = time.Now().Add(90 * time.Second)
		if e.remove {
			h.commit(nil)
			return
		}
		h.progress(fmt.Sprintf("成员%d：0/3，请说和苗 和苗", e.slot))
	case "calibrate":
		if h.calibrating || h.session != nil {
			return
		}
		h.calibrating = true
		h.send("calibration 正在测量，请保持安静")
		go func() { err := calibrateCMCCRoom(); h.completed <- voiceResult{key: "calibration", err: err} }()
	}
}

func serveHousehold() {
	group, err := loadVoiceGroup(configDir + "/voice-group.json")
	if err != nil {
		log.Printf("voice group unavailable: %v", err)
		return
	}
	profiles, err := loadVoiceProfiles()
	if err != nil {
		log.Print("voice profile store unreadable")
		return
	}
	a := &voiceAuthority{data: profiles, persist: storeVoiceProfiles}
	h := household{exchange: a.handle, profiles: profiles, online: true,
		completed: make(chan voiceResult, 2), grouped: group != nil}
	if group != nil {
		if group.Leader {
			go group.listen(a)
		} else {
			h.exchange = group.call
			h.replica = true
			h.online = false
		}
	}
	h.status = fmt.Sprintf("已录入 %d/8 人", profiles.count())
	_ = os.Remove(householdSocket)
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: householdSocket, Net: "unixgram"})
	if err != nil {
		log.Printf("voice socket: %v", err)
		return
	}
	defer c.Close()
	if os.Chmod(householdSocket, 0600) != nil {
		return
	}
	h.send = func(s string) {
		c.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
		_, _ = c.WriteToUnix([]byte(s), &net.UnixAddr{Name: householdClient, Net: "unixgram"})
	}
	var buf [52000]byte
	for {
		h.tick(time.Now())
		select {
		case result := <-h.completed:
			if result.key == "calibration" {
				h.calibrating = false
				if result.err != nil {
					h.send("calibration 测量失败，请暂停播放后重试")
				} else {
					h.send("calibration 校准已保存")
				}
			} else {
				h.result(result)
			}
		default:
		}
		c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, from, err := c.ReadFromUnix(buf[:])
		if os.IsTimeout(err) {
			continue
		}
		if err != nil {
			return
		}
		if from != nil && from.Name == householdClient {
			h.command(buf[:n])
		}
		clear(buf[:n])
	}
}
