// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const interfaceGUID = "{8C8F41AE-C8BE-4BE5-980F-525548625C3F}"

func property(set windows.DevInfo, dev *windows.DevInfoData, guid string, pid windows.DEVPROPID) string {
	id, _ := windows.GUIDFromString(guid)
	key := windows.DEVPROPKEY{FmtID: windows.DEVPROPGUID(id), PID: pid}
	v, _ := windows.SetupDiGetDeviceProperty(set, dev, &key)
	s, _ := v.(string)
	return s
}

type node struct {
	info                      *windows.DevInfoData
	id, parent, name, service string
	compatible                []string
}

func findSpeaker(set windows.DevInfo) (node, error) {
	nodes := make(map[string]node)
	for i := 0; ; i++ {
		dev, err := set.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			break
		}
		if err != nil {
			return node{}, err
		}
		id, err := set.DeviceInstanceID(dev)
		id = strings.ToUpper(id)
		if err != nil || !strings.HasPrefix(id, `USB\VID_1D6B&PID_0104`) {
			continue
		}
		data, _ := set.DeviceRegistryProperty(dev, windows.SPDRP_COMPATIBLEIDS)
		compatible, _ := data.([]string)
		data, _ = set.DeviceRegistryProperty(dev, windows.SPDRP_SERVICE)
		service, _ := data.(string)
		name := property(set, dev, "{540b947e-8b40-45bc-a8a2-6a0b894cbda2}", 4)
		parent := property(set, dev, "{4340a6c5-93fa-4706-972c-7b648008a5a7}", 8)
		nodes[id] = node{dev, id, strings.ToUpper(parent), name, service, compatible}
	}
	var selected node
	for _, n := range nodes {
		if !matchesECM(n.id, nodes[n.parent].name, n.compatible) {
			continue
		}
		if selected.info != nil {
			return node{}, errors.New("检测到多台 ECM 音箱，管理地址相同，请只连接一台")
		}
		selected = n
		fmt.Printf("%s   %s   %s\n", nodes[n.parent].name, n.id, n.service)
	}
	if selected.info == nil {
		return node{}, errors.New("未找到 S1 或 MINI-S1 的 CDC ECM 接口。若已显示 UsbNcm Host Device，可直接使用系统网卡")
	}
	return selected, nil
}

// Install the in-box driver on this one devnode. Never update by hardware ID:
// MI_00 is the serial console on other speakers with exactly the same VID/PID.
func bindWinUSB(set windows.DevInfo, n node) error {
	if strings.EqualFold(n.service, "winusb") {
		return nil
	}
	if n.service != "" {
		return fmt.Errorf("该接口已有驱动 %s", n.service)
	}
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return err
	}
	params, err := set.DeviceInstallParams(n.info)
	if err != nil {
		return err
	}
	params.Flags |= windows.DI_ENUMSINGLEINF
	params.FlagsEx |= windows.DI_FLAGSEX_ALLOWEXCLUDEDDRVS
	inf := filepath.Join(dir, "INF", "winusb.inf")
	if err := params.SetDriverPath(inf); err != nil {
		return err
	}
	if err := set.SetDeviceInstallParams(n.info, params); err != nil {
		return err
	}
	if err := set.BuildDriverInfoList(n.info, windows.SPDIT_CLASSDRIVER); err != nil {
		return err
	}
	defer set.DestroyDriverInfoList(n.info, windows.SPDIT_CLASSDRIVER)
	for i := 0; ; i++ {
		driver, err := set.EnumDriverInfo(n.info, windows.SPDIT_CLASSDRIVER, i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return errors.New("系统未列出 winusb.inf")
		}
		if err != nil {
			return err
		}
		detail, err := set.DriverInfoDetail(n.info, driver)
		if err != nil {
			return err
		}
		if !strings.EqualFold(detail.InfFileName(), inf) {
			continue
		}
		fmt.Println("正在为 CDC ECM 接口安装系统 WinUSB 驱动…")
		var reboot uint32
		install := windows.NewLazySystemDLL("newdev.dll").NewProc("DiInstallDevice")
		ok, _, err := install.Call(0, uintptr(set), uintptr(unsafe.Pointer(n.info)),
			uintptr(unsafe.Pointer(driver)), 0, uintptr(unsafe.Pointer(&reboot)))
		if ok == 0 {
			return err
		}
		if reboot != 0 {
			return errors.New("Windows 要求重启后再运行")
		}
		return nil
	}
}

func devicePath(set windows.DevInfo, n node) (string, error) {
	h, err := set.OpenDevRegKey(n.info, windows.DICS_FLAG_GLOBAL, 0, windows.DIREG_DEV, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return "", err
	}
	key := registry.Key(h)
	defer key.Close()
	ids, _, err := key.GetStringsValue("DeviceInterfaceGUIDs")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return "", err
	}
	if id, _, err := key.GetStringValue("DeviceInterfaceGUID"); err == nil && id != "" {
		ids = append(ids, id)
	}
	// The system WinUSB INF doesn't register an application GUID. Third-party
	// installations such as Zadig already have one and can be used directly.
	if len(ids) == 0 {
		ids = []string{interfaceGUID}
		if err := key.SetStringsValue("DeviceInterfaceGUIDs", ids); err != nil {
			return "", err
		}
		change := windows.PropChangeParams{
			ClassInstallHeader: *windows.MakeClassInstallHeader(windows.DIF_PROPERTYCHANGE),
			StateChange:        windows.DICS_PROPCHANGE, Scope: windows.DICS_FLAG_CONFIGSPECIFIC,
		}
		if err := set.SetClassInstallParams(n.info, &change.ClassInstallHeader, uint32(unsafe.Sizeof(change))); err != nil {
			return "", err
		}
		if err := set.CallClassInstaller(windows.DIF_PROPERTYCHANGE, n.info); err != nil {
			return "", fmt.Errorf("接口 GUID 已登记，请重新插拔 USB 后再运行 (%w)", err)
		}
	}
	for range 40 {
		for _, id := range ids {
			guid, err := windows.GUIDFromString(id)
			if err != nil {
				continue
			}
			paths, err := windows.CM_Get_Device_Interface_List(n.id, &guid, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
			if err == nil && len(paths) > 0 {
				return paths[0], nil
			}
		}
		time.Sleep(125 * time.Millisecond)
	}
	return "", errors.New("WinUSB 接口尚未就绪，请把 USB 线重新插回原端口后再运行")
}

func prepareDevice() (string, error) {
	set, err := windows.SetupDiGetClassDevsEx(nil, "USB", 0, windows.DIGCF_PRESENT|windows.DIGCF_ALLCLASSES, 0, "")
	if err != nil {
		return "", err
	}
	defer set.Close()
	n, err := findSpeaker(set)
	if err != nil {
		return "", err
	}
	if err := bindWinUSB(set, n); err != nil {
		return "", fmt.Errorf("WinUSB 绑定失败 (%w)。请查阅 README.md 中的首次绑定步骤", err)
	}
	return devicePath(set, n)
}
