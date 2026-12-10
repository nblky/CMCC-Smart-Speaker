// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Set by the factory-client build from the public release key.
var factoryKey string

type factoryPackage struct {
	Format, Model, Version, StockLK string
	Files                           map[string]string
	content                         map[string][]byte
	digest                          string
}

func sum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func openFactory(path string) (*factoryPackage, error) {
	key, err := hex.DecodeString(factoryKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("请使用随首装套件发布、带发布公钥的客户端")
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	limits := map[string]int64{"manifest.json": 8192, "manifest.sig": 64, "ROOTFS2.ubi": 47185920, "BOOTIMG2.itb": 6029312, "UBOOT-cold.gfh": 524288, "install.sh": 32768, "backup.py": 32768, "descramble.py": 8192, "reader.bin": 65536, "partitions.json": 8192, "reader-LICENSE": 4096, "maintenance.itb": 16 << 20}
	content := make(map[string][]byte)
	for _, entry := range z.File {
		limit, ok := limits[entry.Name]
		if !ok || content[entry.Name] != nil || entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > uint64(limit) {
			return nil, fmt.Errorf("无效的首装包文件 %q", entry.Name)
		}
		f, err := entry.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		f.Close()
		if err != nil || int64(len(data)) > limit || uint64(len(data)) != entry.UncompressedSize64 {
			return nil, errors.New("首装包读取失败")
		}
		content[entry.Name] = data
	}
	raw := content["manifest.json"]
	if len(content) != len(limits) || !ed25519.Verify(key, raw, content["manifest.sig"]) {
		return nil, errors.New("首装包签名无效或文件不完整")
	}
	var p factoryPackage
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.Format != "cmcc-sl1-factory-v1" || p.Model != "CMCC-SL1" || p.Version == "" || !isDigest(p.StockLK) || len(p.Files) != len(limits)-2 {
		return nil, errors.New("首装清单不匹配")
	}
	delete(content, "manifest.json")
	delete(content, "manifest.sig")
	for name, data := range content {
		if sum(data) != p.Files[name] {
			return nil, fmt.Errorf("校验失败 %s", name)
		}
	}
	p.content, p.digest = content, sum(raw)
	return &p, nil
}

func isDigest(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(s) == s
}

type factorySession struct {
	pkg    *factoryPackage
	dir    string
	mu     sync.Mutex
	device string
	done   chan struct{}
	failed chan bool
	stage  int
}

func (s *factorySession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || peer != "192.168.77.1" {
		http.Error(w, "USB peer required", http.StatusForbidden)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "release" && r.Method == http.MethodGet {
		fmt.Fprint(w, s.pkg.Files["install.sh"])
		return
	}
	if path == "failed" && r.Method == http.MethodPost {
		select {
		case s.failed <- true:
		default:
		}
		fmt.Fprint(w, "received")
		return
	}
	if data, ok := s.pkg.content[path]; ok && r.Method == http.MethodGet && (path == "install.sh" || path == "BOOTIMG2.itb" || path == "ROOTFS2.ubi" || path == "UBOOT-cold.gfh") {
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(data))
		return
	}
	op, id, ok := strings.Cut(path, "/")
	if !ok || !isDigest(id) {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device != id {
		http.Error(w, "device changed", 409)
		return
	}
	backup := filepath.Join(s.dir, id+"-"+s.pkg.digest+"-LK.bin")
	switch {
	case op == "state" && r.Method == http.MethodGet:
		old, err := os.ReadFile(backup)
		switch {
		case os.IsNotExist(err):
			fmt.Fprint(w, "new")
		case err == nil && len(old) == 524288 && sum(old) == s.pkg.StockLK:
			fmt.Fprint(w, "resume")
		default:
			http.Error(w, "invalid local backup", 409)
		}
	case op == "backup" && r.Method == http.MethodPost && id == s.device && s.stage == 0:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 524288))
		if err != nil || len(body) != 524288 || sum(body) != s.pkg.StockLK {
			http.Error(w, "LK backup mismatch", 422)
			return
		}
		if err := saveFactoryBackup(backup, body); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		fmt.Println("原厂 LK 备份已核对", backup)
		s.stage = 1
		fmt.Fprint(w, "saved")
	case op == "event" && r.Method == http.MethodPost && id == s.device:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
		events := []string{"", "ROOTFS2_OK", "BOOTIMG2_OK", "UBOOT_OK"}
		if err != nil || s.stage < 1 || s.stage >= len(events) || string(body) != events[s.stage] {
			http.Error(w, "unexpected stage", 409)
			return
		}
		fmt.Println(string(body))
		s.stage++
		fmt.Fprint(w, "ok")
		if s.stage == len(events) {
			close(s.done)
		}
	default:
		http.NotFound(w, r)
	}
}

func saveFactoryBackup(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		old, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(old, data) {
			return errors.New("本地已有不同的备份")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func backupHelper(p *factoryPackage, mode, dir string) (string, error) {
	tmp, err := os.MkdirTemp("", "sl1-readback-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for _, name := range []string{"backup.py", "descramble.py", "reader.bin", "partitions.json"} {
		if err = os.WriteFile(filepath.Join(tmp, name), p.content[name], 0600); err != nil {
			return "", err
		}
	}
	py, err := exec.LookPath("python3")
	var args []string
	if err != nil && runtime.GOOS == "windows" {
		py, err = exec.LookPath("py")
		args = append(args, "-3")
	}
	if err != nil {
		return "", errors.New("首装备份需要 Python 3.11 或更高版本。USB 采集还需要 PyUSB 和 libusb")
	}
	cmd := exec.Command(py, append(args, filepath.Join(tmp, "backup.py"), mode, dir)...)
	cmd.Stderr = os.Stderr
	if mode == "capture" {
		cmd.Stdout = os.Stdout
		return "", cmd.Run()
	}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	id := strings.TrimSpace(lines[len(lines)-1])
	if !isDigest(id) {
		return "", errors.New("全片备份尚未通过复核")
	}
	return id, nil
}

func runFactory(mode, path, directory string) error {
	p, err := openFactory(path)
	if err != nil {
		return err
	}
	fmt.Printf("%s  %s  首装包签名与文件摘要均通过\n", p.Model, p.Version)
	if mode == "factory-check" {
		return nil
	}
	dir, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	if mode == "factory-backup" {
		_, err = backupHelper(p, "capture", dir)
		return err
	}
	auditMode := "eligible"
	if mode == "factory-backup-check" {
		auditMode = "check"
	}
	identity, err := backupHelper(p, auditMode, dir)
	if err != nil {
		return fmt.Errorf("全片备份校验失败：%w", err)
	}
	fmt.Println("已复核原始 NAND、逻辑镜像、GPT 和分区摘要")
	if mode == "factory-backup-check" {
		return nil
	}
	listener, err := net.Listen("tcp4", "192.168.77.2:18873")
	if err != nil {
		return fmt.Errorf("请先连接 SL1 的 USB 维护网口并确认电脑地址为 192.168.77.2：%w", err)
	}
	session := &factorySession{pkg: p, dir: dir, device: identity, done: make(chan struct{}), failed: make(chan bool, 1)}
	server := http.Server{Handler: session, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 30 * time.Second}
	fmt.Println("USB 安装服务已就绪。配套维护镜像会自动接手；如果使用有控制台的兼容维护系统，可以运行下面一行。")
	fmt.Printf("cd /tmp && wget -O sl1-install.sh http://192.168.77.2:18873/install.sh && echo '%s  sl1-install.sh' | sha256sum -c - && sh sl1-install.sh\n", p.Files["install.sh"])
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	select {
	case err := <-stopped:
		return err
	case <-session.failed:
		server.Close()
		return errors.New("维护系统中止了安装，请保留备份并检查维护日志")
	case <-session.done:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			return err
		}
		fmt.Println("三个分区读回通过。正在等待 B 槽启动，使用旧维护控制台时请正常断电上电。")
		return confirmFactoryBoot(p.Version)
	}
}

// Confirmation uses the custom system's USB API after maintenance releases the gadget.
func confirmFactoryBoot(version string) error {
	jar, _ := cookiejar.New(nil)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Jar: jar, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	d := device{"http://192.168.77.1", client}
	for deadline := time.Now().Add(4 * time.Minute); time.Now().Before(deadline); {
		time.Sleep(2 * time.Second)
		s, err := d.status()
		if err != nil || s.Slot != "B" || s.Upgrade.InstalledVersion != version || !s.SettingsPersistent || !s.Upgrade.InstallReady {
			continue
		}
		var state struct{ Model string }
		if err = d.request("state", "", nil, 0, &state); err == nil && state.Model == "CMCC-SL1" {
			fmt.Println("已确认 CMCC-SL1 从 NAND B 槽启动", version)
			return nil
		}
	}
	return errors.New("已完成写后读回，尚未确认 B 槽启动。正常断电上电后用 status 检查")
}
