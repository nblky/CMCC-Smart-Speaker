// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/hirochachacha/go-smb2"
	"github.com/vmware/go-nfs-client/nfs"
	"github.com/vmware/go-nfs-client/nfs/rpc"
)

// The export and the music folder are separate. Never expose the parent of Root.
type musicShare struct {
	URL      string `json:"url"`
	Root     string `json:"root"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

func savedShare() musicShare {
	var s musicShare
	b, err := os.ReadFile(path.Join(configDir, "music-share.json"))
	if err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func validMusicPath(p string) bool {
	return (p == "" || (p != "." && fs.ValidPath(p))) && !strings.ContainsAny(p, "\\:\x00\r\n") && len(p) < 2048
}

func (s musicShare) address() (*url.URL, error) {
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "nfs" && u.Scheme != "smb") || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" || !net.ParseIP(u.Host).IsPrivate() || net.ParseIP(u.Host).To4() == nil {
		return nil, errors.New("请输入 nfs://内网IP/导出路径 或 smb://内网IP/共享名")
	}
	share := strings.TrimPrefix(u.Path, "/")
	if share == "" || !validMusicPath(share) || !validMusicPath(s.Root) || (u.Scheme == "smb" && strings.Contains(share, "/")) {
		return nil, errors.New("请分别填写共享路径和音乐子目录")
	}
	return u, nil
}

// Only the directory and file read operations are exposed. Each request owns
// its mount so changing the settings cannot redirect an in-progress read.
type shareReader struct {
	list  func(string) ([]os.FileInfo, error)
	open  func(string) (io.ReadSeeker, error)
	close func()
}

func (s musicShare) connect(ctx context.Context) (*shareReader, error) {
	u, err := s.address()
	if err != nil {
		return nil, err
	}
	if u.Scheme == "nfs" {
		m, err := nfs.DialMount(u.Host)
		if err != nil {
			return nil, errors.New("NFS 服务不可用")
		}
		m.SetTimeout(5 * time.Second)
		v, err := m.Mount(u.Path, rpc.NewAuthUnix("cmcc-speaker", 1000, 1000).Auth())
		if err != nil {
			m.Close()
			return nil, errors.New("NFS 挂载失败，请检查导出路径和访问权限")
		}
		v.SetTimeout(6 * time.Second)
		return &shareReader{
			close: func() { v.Close(); m.Unmount(); m.Close() },
			list: func(dir string) ([]os.FileInfo, error) {
				rows, err := v.ReadDirPlus(dir)
				var files []os.FileInfo
				for _, f := range rows {
					if f.Attr.IsSet && (f.IsDir() || f.Attr.Attr.Type == nfs.NF3Reg) {
						files = append(files, f)
					}
				}
				return files, err
			},
			open: func(file string) (io.ReadSeeker, error) { return v.Open(file) },
		}, nil
	}
	d := net.Dialer{Timeout: 4 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Host, "445"))
	if err != nil {
		return nil, errors.New("SMB 服务不可用")
	}
	dial := smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: s.User, Password: s.Password}}
	session, err := dial.DialContext(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, errors.New("SMB 登录失败，请检查账号和密码")
	}
	session = session.WithContext(ctx)
	mount, err := session.Mount(strings.TrimPrefix(u.Path, "/"))
	if err != nil {
		session.Logoff()
		conn.Close()
		return nil, errors.New("无法打开 SMB 共享")
	}
	mount = mount.WithContext(ctx)
	var stream *smb2.File
	return &shareReader{
		close: func() {
			if stream != nil {
				stream.Close()
			}
			mount.Umount()
			session.Logoff()
			conn.Close()
		},
		list: mount.ReadDir,
		open: func(file string) (io.ReadSeeker, error) {
			stream, err = mount.Open(file)
			return stream, err
		},
	}, nil
}

func musicAudioFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".aac", ".flac", ".m4a", ".mp3", ".ogg", ".opus", ".wav":
		return true
	}
	return false
}

func (s musicShare) browse(ctx context.Context, dir string) ([]musicItem, error) {
	if !validMusicPath(dir) {
		return nil, errors.New("无效目录")
	}
	r, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	files, err := r.list(path.Join(".", s.Root, dir))
	if err != nil {
		return nil, errors.New("读取目录失败，请检查音乐子目录和权限")
	}
	items := []musicItem{}
	for _, f := range files {
		name := f.Name()
		if strings.HasPrefix(name, ".") || !validMusicPath(name) || strings.Contains(name, "/") {
			continue
		}
		if !f.IsDir() && (!f.Mode().IsRegular() || !musicAudioFile(name) || f.Size() <= 0) {
			continue
		}
		items = append(items, musicItem{ID: path.Join(dir, name), Title: name, Folder: f.IsDir(), Size: f.Size()})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Folder != items[j].Folder {
			return items[i].Folder
		}
		return items[i].Title < items[j].Title
	})
	return items, nil
}

// The NFS client only implements absolute and relative seeks. ServeContent
// also asks for the end offset when handling FFmpeg's HTTP Range requests.
type shareFile struct {
	io.ReadSeeker
	size int64
}

func (f shareFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		return f.ReadSeeker.Seek(f.size+offset, io.SeekStart)
	}
	return f.ReadSeeker.Seek(offset, whence)
}
