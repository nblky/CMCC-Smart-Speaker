#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""校验 CMCC 升级包，通过音箱 Web 接口检查或安装。需要 Python 3.10+。"""
import argparse
import getpass
import hashlib
import http.client
import ipaddress
import json
import sys
import tarfile
from pathlib import Path

# Current format, legacy transition format, system and boot payload names.
TARGETS = {
    'CMCC-S1': ('cmcc-s1-sysupgrade-v3', 'cmcc-s1-sysupgrade-v2', 'system.ubifs', 'boot.img'),
    'CMCC-SL1': ('cmcc-sl1-ab-v2', 'cmcc-sl1-ab-v1', 'rootfs.squashfs', 'boot.itb'),
    'CMCC-MINI S1I': ('cmcc-mini-s1i-recovery-v2', None, 'system.ubifs', 'kernel.uImage'),
}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def inspect_package(blob):
    import io
    with tarfile.open(fileobj=io.BytesIO(blob), mode='r:gz') as archive:
        def entry(name, limit):
            item = archive.next()
            require(item and item.isfile() and item.name == name and 0 < item.size <= limit,
                    f'升级包内容不符合要求，预期 {name}')
            return archive.extractfile(item)
        raw = entry('manifest.json', 4096).read()
        meta = json.loads(raw)
        model = meta['model']
        require(model in TARGETS, '不支持该型号')
        normal, old, system, boot = TARGETS[model]
        legacy = old is not None and meta['format'] == old
        require(legacy or meta['format'] == normal, '不支持该固件格式')
        tag = hashlib.sha256(raw).hexdigest()
        if legacy:
            require(len(entry('manifest.sig', 64).read()) == 64, '过渡包签名长度错误')
        else:
            require(entry('manifest.sha256', 64).read() == tag.encode(), '清单摘要不符')
        for key, name in [('system', system), ('boot', boot)]:
            part = entry(name, 110 << 20)
            digest = hashlib.sha256()
            while data := part.read(1 << 20):
                digest.update(data)
            require(part.tell() == meta[key]['bytes'] and digest.hexdigest() == meta[key]['sha256'],
                    f'{name} 长度或 SHA-256 不符')
        require(archive.next() is None, '升级包有额外内容')
    return meta, tag, legacy


class Speaker:
    def __init__(self, address):
        ip = ipaddress.IPv4Address(address)
        require(ip.is_private and not ip.is_unspecified and not ip.is_multicast, '请提供 USB 或局域网 IPv4 地址')
        self.address = str(ip)
        self.cookie = ''
        self.legacy = False

    def request(self, action, body=None):
        # One explicit address, no proxies, redirects or automatic write retries.
        conn = http.client.HTTPConnection(self.address, timeout=240)
        headers = {'Cookie': self.cookie}
        method = 'GET'
        if body is not None:
            method = 'POST'
            # Only legacy Web firmware understands the old request header.
            headers['X-SL1-Request' if self.legacy else 'X-CMCC-Request'] = '1'
            headers['Content-Type'] = 'application/octet-stream'
            if not isinstance(body, bytes):
                body = json.dumps(body).encode()
                headers['Content-Type'] = 'application/json'
        try:
            conn.request(method, '/api/' + action, body, headers)
            response = conn.getresponse()
            if action == 'login':
                self.cookie = response.getheader('Set-Cookie', '').split(';')[0]
            value = json.loads(response.read(2 << 20))
            if not 200 <= response.status < 300:
                raise ValueError(value.get('error', f'HTTP {response.status}'))
            return value
        finally:
            conn.close()


def update(device, blob, install):
    meta, tag, legacy = inspect_package(blob)
    model, version = meta['model'], meta['version']
    print(f'{model}  {version}  {meta["format"]}  镜像摘要通过')
    if legacy:
        print('旧系统过渡包，签名由旧系统验证。迁移后需重新配置。')
    if not device:
        return
    device.legacy = legacy
    if not device.request('session')['admin']:
        device.request('login', {'password': getpass.getpass('Web 密码或 PIN ')})
    require(device.request('state')['model'] == model, '机型不匹配，已停止上传')
    status = device.request('firmware-status')
    print('当前版本', status['upgrade'].get('installedVersion', '未知'))
    require(status['upgrade']['installReady'] and status.get('settingsPersistent'),
            '设备未就绪，请查看系统页的分区、Recovery 和升级状态')
    checked = device.request('firmware-stage', blob)
    require(checked['id'] == tag and checked['package'] == meta and checked['installReady'],
            '设备校验结果不一致或无法安装，已停止')
    print('设备校验通过')
    if not install:
        return
    if checked.get('usbRecovery'):
        print('本次需 USB Recovery 二次上传。请在重启后打开 USB 管理地址，再上传同一文件。')
    print('仅安装来自可信来源的固件。写入期间保持供电，安装后会重启。')
    if input(f'输入 {model} 确认安装 {version}，其他输入取消\n> ').strip() != model:
        print('已取消')
        return
    try:
        if model == 'CMCC-SL1':
            result = device.request('firmware-install?id=' + tag, blob)
        else:
            result = device.request('firmware-install', {'id': tag})
        require(result is True, '未收到安装确认')
    except Exception:
        print('请检查设备升级状态，不要立即重复安装。', file=sys.stderr)
        raise
    print('设备已接受安装请求。请在重启后核对系统版本、启动槽和 Recovery 状态。')
    if legacy and model == 'CMCC-S1':
        print('确认新系统启动成功后，如提示需要 Recovery，请按说明单独更新 Recovery。')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('file', type=Path, help='同型号普通包或过渡包 .tar.gz')
    parser.add_argument('--device', help='设备 IPv4 地址。省略时仅在本地检查文件')
    parser.add_argument('--install', action='store_true', help='设备验证后交互确认安装。默认仅校验')
    args = parser.parse_args()
    require(not args.install or args.device, '安装需要 --device')
    require(args.file.is_file() and 0 < args.file.stat().st_size <= 110 << 20, '请选择有效升级包')
    update(Speaker(args.device) if args.device else None, args.file.read_bytes(), args.install)


if __name__ == '__main__':
    try:
        main()
    except (OSError, EOFError, KeyError, TypeError, ValueError, tarfile.TarError, http.client.HTTPException) as error:
        sys.exit(f'升级工具已停止。{error}')
