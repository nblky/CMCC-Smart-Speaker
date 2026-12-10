// SPDX-License-Identifier: GPL-2.0-only
// Host-side installer for the CMCC-SL1 signed, dual-slot firmware protocol.
package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"
)

type device struct {
	base string
	http *http.Client
}
type status struct {
	Slot, BootMode     string
	SettingsPersistent bool
	Upgrade            struct {
		InstalledVersion, Reason   string
		InstallReady, SignedUpload bool
	}
}
type staged struct {
	ID           string
	InstallReady bool
	Package      struct{ Format, Model, Version string }
}
type responseError struct {
	code    int
	message string
}

func (e responseError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.code, e.message) }

func (d device) request(action, contentType string, body io.Reader, size int64, out any) error {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequest(method, d.base+"/api/"+action, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-SL1-Request", "1")
	}
	res, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var failure struct{ Error string }
		_ = decoder.Decode(&failure)
		return responseError{res.StatusCode, failure.Error}
	}
	return decoder.Decode(out)
}

func (d device) status() (status, error) {
	var s status
	err := d.request("firmware-status", "", nil, 0, &s)
	var failure responseError
	if errors.As(err, &failure) && failure.code == 401 {
		password := os.Getenv("SL1_WEB_PASSWORD")
		if password == "" {
			return s, errors.New("设备要求登录，请设置 SL1_WEB_PASSWORD 后重试")
		}
		data, _ := json.Marshal(map[string]string{"password": password})
		var result any
		if err = d.request("login", "application/json", bytes.NewReader(data), int64(len(data)), &result); err != nil {
			return s, err
		}
		err = d.request("firmware-status", "", nil, 0, &s)
	}
	if err != nil {
		return s, err
	}
	if (s.Slot != "A" && s.Slot != "B") || s.BootMode != "nand" || !s.Upgrade.SignedUpload {
		return s, errors.New("此设备未提供 SL1 NAND A/B 升级接口")
	}
	return s, nil
}

func (d device) upload(action string, file *os.File, out any) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	st, err := file.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 {
		return errors.New("请选择有效的 SL1 升级包文件")
	}
	// The HTTP transport closes its request body. Keep the same open file for both passes.
	return d.request(action, "application/octet-stream", io.LimitReader(file, st.Size()), st.Size(), out)
}

func (d device) run(mode, filePath string) error {
	s, err := d.status()
	if err != nil {
		return err
	}
	var board struct{ Model string }
	if err = d.request("state", "", nil, 0, &board); err != nil {
		return err
	}
	if board.Model != "CMCC-SL1" {
		return fmt.Errorf("设备型号为 %q，需要 CMCC-SL1", board.Model)
	}
	fmt.Printf("%s  当前槽 %s  版本 %s\n", board.Model, s.Slot, s.Upgrade.InstalledVersion)
	if mode == "status" {
		fmt.Printf("可安装 %t  %s\n", s.Upgrade.InstallReady, s.Upgrade.Reason)
		return nil
	}
	if !s.Upgrade.InstallReady {
		return fmt.Errorf("设备未就绪：%s", s.Upgrade.Reason)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	var checked staged
	fmt.Println("正在由音箱校验升级包签名与镜像摘要…")
	if err = d.upload("firmware-stage", f, &checked); err != nil {
		return err
	}
	hash, err := hex.DecodeString(checked.ID)
	if err != nil || len(hash) != 32 || !checked.InstallReady || checked.Package.Model != "CMCC-SL1" || checked.Package.Format != "cmcc-sl1-ab-v1" || checked.Package.Version == "" {
		return errors.New("设备返回了不匹配的包信息")
	}
	fmt.Printf("校验通过  %s  %s\n", checked.Package.Version, checked.ID)
	if mode == "check" {
		return nil
	}
	target := "A"
	if s.Slot == "A" {
		target = "B"
	}
	fmt.Printf("正在写入 %s 槽并读回校验…\n", target)
	var installed bool
	err = d.upload("firmware-install?id="+checked.ID, f, &installed)
	if err != nil {
		return fmt.Errorf("安装请求未获确认，请用 status 查看设备状态：%w", err)
	}
	if !installed {
		return errors.New("设备未确认安装")
	}
	fmt.Println("设备正在重启，等待新槽健康确认…")
	poll := d
	quick := *d.http
	quick.Timeout = 4 * time.Second
	poll.http = &quick
	var last string
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end); {
		time.Sleep(2 * time.Second)
		current, err := poll.status()
		if err != nil {
			last = err.Error()
			continue
		}
		last = fmt.Sprintf("槽 %s，版本 %s，%s", current.Slot, current.Upgrade.InstalledVersion, current.Upgrade.Reason)
		if current.Slot == target && current.Upgrade.InstalledVersion == checked.Package.Version && current.Upgrade.InstallReady && current.SettingsPersistent {
			fmt.Printf("已确认从 %s 槽启动 %s\n", target, checked.Package.Version)
			return nil
		}
	}
	return fmt.Errorf("设备已接受升级，但尚未确认新槽启动。最后状态：%s", last)
}

func main() {
	addr := flag.String("addr", "http://192.168.77.1", "音箱 USB 或 Wi-Fi 管理地址")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "CMCC-SL1 签名 A/B 刷机工具\n用法：sl1-flash [-addr URL] status | check 升级包 | install 升级包\ncheck 只校验。install 写入备用槽并等待重启确认。")
		fmt.Fprintln(os.Stderr, "首装模式：factory-check 首装包 | factory-backup 首装包 新备份目录 | factory-backup-check 首装包 备份目录 | factory-install 首装包 备份目录（需先进入 SL1 RAM 维护环境）")
		flag.PrintDefaults()
	}
	flag.Parse()
	args := flag.Args()
	if len(args) == 2 && args[0] == "factory-check" || len(args) == 3 && (args[0] == "factory-backup" || args[0] == "factory-backup-check" || args[0] == "factory-install") {
		dir := ""
		if len(args) == 3 {
			dir = args[2]
		}
		if err := runFactory(args[0], args[1], dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if !(len(args) == 1 && args[0] == "status" || len(args) == 2 && (args[0] == "check" || args[0] == "install")) {
		flag.Usage()
		os.Exit(2)
	}
	u, err := url.Parse(*addr)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		fmt.Fprintln(os.Stderr, "管理地址格式错误")
		os.Exit(2)
	}
	jar, _ := cookiejar.New(nil)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Jar: jar, Timeout: 3 * time.Minute, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	file := ""
	if len(args) > 1 {
		file = args[1]
	}
	if err := (device{strings.TrimRight(*addr, "/"), client}).run(args[0], file); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
