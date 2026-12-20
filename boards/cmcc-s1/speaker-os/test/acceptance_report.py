# SPDX-License-Identifier: GPL-2.0-only
"""Write a local, human-readable guide to one completed S1 regression run."""
import json
from pathlib import Path
import re
from statistics import median


def render(out, logs, record, target, voice):
    link = logs.relative_to(out)
    candidate, old = record['candidate'], record['previous']
    memory, hashes = record['memoryKiB'], record['sha256']
    build = json.loads((out / 'report.json').read_text())
    minimum = record['minimumStageBytes']
    size_rows = []
    for name, key in [('启动镜像', 'boot'), ('根文件系统 UBIFS', 'system')]:
        before = old[key]['bytes']
        after = candidate[key]['bytes']
        size_rows.append(f'| {name} | {before:,} | {after:,} | {(after-before)/1024:+,.0f} |')
    baseline_note = ''
    if 'baseline' in record:
        baseline = record['baseline']
        stats = baseline['summary']
        baseline_note = (f"原版 `{old['version']}` 实机 USB 采样始于 {baseline['startedAt']}。"
                         f"{stats['elapsedSeconds']:,.1f} 秒内共 {stats['samples']:,} 个样本。"
                         f"可用内存中位数 {stats['medianAvailableKiB']/1024:.2f} MiB，"
                         f"范围 {stats['minAvailableKiB']/1024:.2f} 至 {stats['maxAvailableKiB']/1024:.2f} MiB。"
                         f"整机 CPU 平均忙碌率 {stats['cpuBusyPercent']:.2f}%。"
                         '采样时未控制用户活动。评估优化收益需在同一台 S1 上用相同负载复测新版。')
    buildroot = re.search(r'Buildroot ([\d.]+) Configuration', (out / 'rootfs/.config').read_text())[1]
    vue = json.loads(Path('app/speaker-ui/package.json').read_text())['dependencies']['vue']
    sherpa = re.search(r'CMCC KWS sherpa-onnx ([\d.]+) ready', voice)[1]
    ui_note = ('镜像包含独立 Vue 资源。' if any('/cmcc-speaker-ui/' in name for name in record['installed'])
               else '默认管理页内嵌在 cmcc-web 中。虚拟机检查了 Go 首页和旧书签。以下 Vue 测试仅用于独立服务包。')
    summary = [line for line in target.splitlines() if 'message IDs' in line or 'ELF files' in line]
    extra = []
    if 'usb-board.json' in record['logs']:
        board = json.loads((logs / 'usb-board.json').read_text())
        data = board['volumes']['data']
        extra.append(f"\n- [原系统 USB 只读采样]({link}/usb-board.json)于 {board['checkedAt']} 读取 "
                     f"`{board['board']['version']}`。CPU 有 {board['oppCount']} 档，策略上限 "
                     f"{board['policyMaxKHz']/1000:g} MHz，温度 {board['thermalC']:g} °C。"
                     f"数据分区有 {data['good']} 个好块、{data['bad']} 个坏块和 {data['corrupted']} 个损坏块。"
                     "块数无法换算成剩余暂存容量。")
    if 'badData' in record:
        extra.append(f"\n- [模拟 NAND]({link}/nand-bad-data.log)在数据分区的全盘第 1192 和 1600 号擦除块注入坏块。"
                     f"[Recovery]({link}/install-bad-data.log)完成故障重试、镜像读回和设置保留检查。"
                     f"模拟空卷暂存可用 {record['badData']['simulatedFreeBytes']:,} B。位置为测试设定，实机剩余容量需单独测量。")
    if 'kernelPair' in record:
        prior, fresh = (record['kernelPair'][label] for label in ('previous', 'current'))
        before, after = prior['median'], fresh['median']
        board, new_board = prior['board'], fresh['board']
        extra.append(f"\n- [内核对照]({link}/kernel-inputs.json)固定本版根文件系统和测试程序，交替启动两份虚拟机内核各三次。"
                     f"S1 板用压缩内核从 {board['bytes']:,} B 降至 {new_board['bytes']:,} B。"
                     f"ARM64 头记录的映像内存范围从 {board['imageSize']//1024:,} 降至 {new_board['imageSize']//1024:,} KiB。"
                     f"QEMU 启动日志中代码、读写数据、只读数据和 BSS 合计为 {before['kernelSectionsKiB']:,} 和 "
                     f"{after['kernelSectionsKiB']:,} KiB。每次取最后五秒的中位数，再取三次中位数，"
                     f"可用内存为 {before['availableKiB']:,} 和 {after['availableKiB']:,} KiB。"
                     "映像范围包含对齐填充。各项指标有重叠，不能相加或当作实机节省值。")
    if 'kernel-profiles.log' in record['logs']:
        count = (logs / 'kernel-profiles.log').read_text().count('Rejected:')
        extra.append(f' [三套内核配置]({link}/kernel-profiles.log)拒绝 {count} 份错误副本。')
    if 'ramSteady' in record:
        before, after = (record['ramSteady'][name]['median'] for name in ('previous', 'current'))
        extra.append(f"\n- [额外 RAM 对照]({link}/steady-ram-current-1.log)每版重复三次启动。每次恢复后采集 13 组读数，"
                     f"取最后五组的中位数，再取三次启动的中位数。旧版与本版可用内存为 {before['availableKiB']:,} 和 "
                     f"{after['availableKiB']:,} KiB，五项服务 PSS 合计为 {before['totalPssKiB']:,} 和 "
                     f"{after['totalPssKiB']:,} KiB。单次启动读数受缓存及调度影响。")
    if 'serviceTrial' in record:
        service = record['serviceTrial']
        extra.append(f"\n- [独立服务包]({link}/verified-services.log)含测试标记，共 {service['testPackageBytes']:,} B。"
                     f"[224 MiB 虚拟机]({link}/service-trial.log)验证签名、序号、Rust 与 Vue 切换、进程异常后恢复内置版本、"
                     "确认摘要和 UBIFS 重新挂载。测试期间网关保持运行。"
                     f"临时验证工具 {service['temporaryVerifierBytes']:,} B 和一次性公钥只进入测试环境。")
        if 'activeSlotKiB' in service:
            extra.append(f"\n- 镜像的 `cmcc-web` 已包含验签和启动选择器。未配置公钥时只运行内置版本。"
                         f"临时配置测试公钥后，单个启用的 Rust 和 Vue 槽位占用 {service['activeSlotKiB']:,} KiB tmpfs。"
                         "杀掉试运行进程后恢复已确认版本。清空 RAM 槽位并重挂 UBIFS 后，启动脚本忽略半包。"
                         "损坏当前包后恢复上一版，保留发布序号上限。两个包均损坏后恢复内置版本。实机断电未测。")
    if record.get('serviceTrial', {}).get('keyOwners'):
        extra.append(f"\n- [服务切换时的实体键]({link}/service-trial.log)在同一网关下验证了七次 Rust 进程身份。"
                     "每次内置启动、切换或回退都用虚拟键把 33% 调到 42% 再调回 33%，核对事件、网页和两个声道。")
    if 'modelReplay' in record:
        replay = record['modelReplay']
        extra.append(f"\n- 对照 [{replay['version']}]({link}/graphs-previous.log)和[本版]({link}/graphs-current.log)，"
                     f"唤醒输入中有 {len(replay['changed'])} 个 ORT 文件摘要不同。900 个正例、1,720 个错位负例、"
                     f"三段连续负例和 240 个指令逐项结果一致。同响度语音命中 {replay['hits']['0']}/180，"
                     f"连续负例误触 {sum(replay['reelHits'])} 次。合成回放不能代表真人远场表现。")
    if 'serviceCold' in record:
        extra.append(f"\n- 五台独立的 224 MiB 虚拟机依次启动，只传递模拟的 107 MiB 数据分区。"
                     f"[安装两版]({link}/cold-initial.log)后[自动恢复最新版]({link}/cold-latest.log)。"
                     f"当前包损坏后[回到前一版]({link}/cold-rollback.log)，两个包损坏后"
                     f"[使用内置版本]({link}/cold-embedded.log)，[再次冷启动]({link}/cold-repeat.log)仍使用内置版本。"
                     "五轮音量均为 33%，最高成功序号为 3。传输前正常卸载数据卷，未模拟写入中断电。")
    if 'PASS: HA speech only' in voice:
        extra.append('\n- C++ 卫星使用 Protobuf Lite，仅由 HA 流水线选择 STT 与 TTS。'
                     '读取旧本地后端偏好并收到过期指令后仍走 HA，本地语速状态不可用，旧偏好保留。')
    meter_log = 'voice-meter.log' if 'voice-meter.log' in record['logs'] else 'voice.log'
    if 'PASS: WAK4 primary progress' in (logs / meter_log).read_text():
        extra.append(f'\n- [唤醒词打断与主路计数]({link}/{meter_log})在 ARM64 容器中验证异常重建和静音恢复，'
                     '合成正例产生一次主路命中和一次带词组 ID 的 ESPHome 请求，四个方向槽位均为零。')
    if 'trialWatch' in record:
        watch = record['trialWatch']
        diff = watch['delta']
        extra.append(f"\n- [四麦与单路唤醒进度]({link}/trial-watch.log)共 {watch['samples']} 个模拟静音输入样本。"
                     f"采集 {diff['periods']} 个周期，主路确认 {diff['confirmedFrames']} 帧，"
                     f"发送错误 {diff['sendErrors']} 次，XRUN {diff['xruns']} 次，超过 10 ms 的周期 {diff['overBudget']} 个。"
                     '确认帧按 64 帧一组上报。物理板的处理时延和实时余量仍需实测。')
    if 'trialMic' in record:
        mic = record['trialMic']
        extra.append(f"\n- [224 MiB 麦克风专项]({link}/trial-mic.log)检查开麦后四路模拟输入与采集计数，"
                     f"当时唤醒进程匿名内存为 {mic['open']['kwsAnonKiB']:,} KiB。再次静音后检查子进程退出、"
                     '电平与读数清空。两个媒体声道始终静音。还需检查真实麦克风接线和声学表现。')
    if 'upstream-versions.json' in record['logs']:
        extra.append(f' [上游发布记录]({link}/upstream-versions.json)')
    if {'trial-initial.log', 'trial-224m-initial.log'} <= record['logs'].keys():
        extra.append(f' [256 MiB]({link}/trial-initial.log) 与 [224 MiB]({link}/trial-224m-initial.log) 启动复测将合成调档扫描与网关启动分开，核对首次操作前的事件与静音状态。')
    if 'hardware-busybox-fixture.log' in record['logs']:
        extra.append(f' [ARM64 BusyBox 检查脚本测试]({link}/hardware-busybox-fixture.log)使用模拟目录。')
    if 'transport.log' in record['logs']:
        extra.append(f' [完整镜像模拟传输]({link}/transport.log)使用发布版 PyUSB 和 pyamlboot。')
    if 'board-faults.log' in record['logs']:
        faults = (logs / 'board-faults.log').read_text().splitlines()
        count = sum(row.startswith('Rejected:') for row in faults)
        extra.append(f' [设备树测试]({link}/board-faults.log)核对 {int(faults[0].split()[0])} 个属性与引用，'
                     f'拒绝 {count} 个错误配置副本。')
    comparison = ''
    if 'mixer-comparison.json' in record['logs']:
        data = json.loads((logs / 'mixer-comparison.json').read_text())
        old_rust, new_rust = data['previous'], data['current']
        if new_rust['sha256'] != record['installed']['/usr/bin/cmcc-sserverd']:
            raise ValueError('mixer comparison does not match installed Rust service')
        comparison = (f"\n- [混音器专项对照]({link}/mixer-comparison.json)在同一来宾中交替运行两个版本，各三轮。"
                      f"101 次往返的中位数从 {median(old_rust['sweep101us'])/1000:.2f} ms 降至 "
                      f"{median(new_rust['sweep101us'])/1000:.2f} ms。可执行文件从 {old_rust['bytes']:,} B 降至 "
                      f"{new_rust['bytes']:,} B，PSS 中位数从 {median(old_rust['pssKiB'])} KiB 变为 "
                      f"{median(new_rust['pssKiB'])} KiB。该对照没有启动网关和语音服务。")
    if 'kwsComparison' in record:
        libs = record['kwsComparison']
        if libs['candidateSha256'] != record['installed']['/usr/lib/libsherpa-onnx-c-api.so']:
            raise ValueError('KWS library comparison does not match the installed library')
        before, after = libs['referenceBytes'], libs['candidateBytes']
        extra.append(f'\n- [唤醒库对照]({link}/kws-reference.log)使用同一检测器、模型和运行库。'
                     f'sherpa C API 库由 {before:,} B 缩至 {after:,} B，减少 {(before-after)/(1<<20):.2f} MiB。'
                     '20 个起点、120 个多音色正例与 112 个负例的逐条触发结果一致。')
    if 'comparison-240.json' in record['logs']:
        comparison240 = json.loads((logs / 'comparison-240.json').read_text())
        if any(comparison240[key] != value for key, value in record['kwsComparison'].items()):
            raise ValueError('paired KWS run does not match tested libraries')
        full, slim = comparison240['full'], comparison240['slim']
        extra.append(f'\n- [240 分钟配对回放]({link}/comparison-240.json)中，'
                     f"[完整库]({link}/full-240.log)和[精简库]({link}/slim-240.log)的峰值 RSS 分别为 "
                     f"{full['peakRssKiB']:,} 和 {slim['peakRssKiB']:,} KiB。"
                     f"匿名内存增量分别为 {full['deltaAnonKiB']:,} 和 {slim['deltaAnonKiB']:,} KiB。"
                     '不同轮次的匿名内存有波动，仍需实机长测。')
    acoustic = []
    if '20/20 keyword offsets detected once each' in voice:
        acoustic.append('同一段正例以不同起点回放，20 次均命中一次。')
    for group, hits, trials, negatives in re.findall(
            r'(clips|holdout): (\d+)/(\d+) positive trials, 0/(\d+) negative triggers', voice):
        name = '和苗和苗' if group == 'clips' else '禾苗禾苗（同音字）'
        acoustic.append(f'“{name}”合成组命中 {hits}/{trials}，{negatives} 条负例无误触。')
    if acoustic:
        acoustic.append('这些合成样本可用于回归，还需实测真人唤醒率和播放中每小时误触次数。')
    if 'ortComparison' in record:
        replay = record['ortComparison']
        acoustic.append('\n\n### ONNX Runtime 单独对照\n\n'
                        '使用相同的检测器、sherpa 库、三个 ORT 图、配置和音频。'
                        '核对 900 个正例、1,720 个错位负例、3 段连续负例和 240 次连读或停顿指令，'
                        '两套运行库的逐条检测结果一致。CPU 时间和峰值 RSS 采样范围为前三组背景测试，'
                        '不含最后的指令组。容器数据需在真实 Cortex-A53 上复测。\n\n'
                        '| 运行库 | 字节 | 进程 CPU 秒 | 采样峰值 RSS KiB |\n| --- | ---: | ---: | ---: |\n')
        for key, label, name in [('previous', '对照', 'reference'), ('current', '候选', 'candidate')]:
            data = replay[key]
            acoustic.append(f"| [{label}]({link}/ort-{name}.log) | {data['runtimeBytes']:,} | "
                            f"{data['cpuMs']/1000:.2f} | {data['peakRssKiB']:,} |\n")
        measured = replay['current']
        acoustic.append(f"\n合成背景测得，同响度语音下命中 {measured['hits']['0']}/180，连续负例中误触 "
                        f"{sum(measured['reelHits'])} 次，连读开灯命中 {measured['commands'][0]}/60。"
                        "这些读数只反映合成回归集，家庭电视背景、远场和播放打断还需要实测。\n")
    if 'kwsBackground' in record:
        replay = record['kwsBackground']
        acoustic.append('\n\n### 合成语音对照\n\n'
                        '两版使用相同的三个 ORT 图、词表和共享库，保留各自的检测器和 CPU 配置。'
                        '三组各 12 个唤醒样本，每个样本测试五个起点。每列正例含 180 次试验。'
                        '信噪比按整段语音与背景的能量比计算。背景是合成普通话，不含真实房间声学或音乐。'
                        '负例错开十个起点，另将每组负例连续拼接为一段。\n\n'
                        '| 检测程序 | 无混音 | 20 dB | 10 dB | 5 dB | 0 dB | 1,720 次负例误触 | 三段连续误触 | 匿名内存 KiB，末次 |\n'
                        '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n')
        for key, label in [('previous', '对照'), ('current', '候选')]:
            data = replay[key]
            counts = ' | '.join(str(data['hits'][level]) for level in ('clean', '20', '10', '5', '0'))
            acoustic.append(f"| [{label}]({link}/kws-background-{key}.log) | {counts} | {data['negativeHits']} | "
                            f"{sum(data['reelHits'])} | {data['anonKiB'][-1]:,} |\n")
        a, b = replay['previous'], replay['current']
        acoustic.append(f"\n每轮加速回放 {a['audioMs']/1000:,.3f} 秒音频，检测进程消耗 CPU 时间分别为 "
                        f"{a['cpuMs']/1000:.2f} 和 {b['cpuMs']/1000:.2f} 秒。另测唤醒词紧接开灯、播放音乐两类指令，"
                        f"分别含连读和停顿，四组各 60 次。对照命中 {a['commands']}，候选命中 {b['commands']}。"
                        '这些数字不含 ASR 正确率。合成语料参与了参数选择，需另测真人和真实设备。')
    streams = sorted(record['streams'].items(), key=lambda item: item[1]['positives'])
    if streams:
        acoustic.append('\n\n### 唤醒进程连续回放\n\n'
                        '各轮在独立的 ARM64 容器进程中加速处理音频。每分钟音频插入同一段正例，每段恰好触发一次，'
                        '其余为负例与静音。内存单位为 KiB，起点取 64 次重置后的采样。音频时长不代表实机运行时间。\n\n'
                        '| 日志 | 音频秒数 | 正例数 | 线程 | 起始 RssAnon | 结束 RssAnon | 增量 | VmHWM |\n'
                        '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n')
        for name, run in streams:
            acoustic.append(f"| [{name}]({link}/{name}) | {run['audioSeconds']:,.3f} | {run['positives']:,} | "
                            f"{run['threads']} | {run['startAnonKiB']:,} | {run['endAnonKiB']:,} | "
                            f"{run['deltaAnonKiB']:+,} | {run['peakRssKiB']:,} |\n")
    rows = [f'| [{name}]({name}) | {(out/name).stat().st_size:,} | {(out/name).stat().st_size/(1<<20):.2f} | `{sha}` |'
            for name, sha in hashes.items() if name.startswith(('trial/images/', 'upgrade/', 'images/', 'rootfs/rootfs.ubifs'))]
    values = ['| ' + name + ' | ' + ' | '.join(f'{memory[mode][name]:,}' for mode in ('trial', 'ram', 'nand')) + ' |'
              for name in memory['nand']]
    mute_rows = [f"| [{mode}]({link}/{mode}.log) | {sample['activeKiB']:,} | {sample['mutedKiB']:,} | "
                 f"{sample['deltaKiB']/1024:+.2f} |" for mode, sample in record['muteMemory'].items()]
    sweep = '、'.join(f"[{mode}]({link}/{mode}.log) {us/1000:.2f} ms" for mode, us in record['mixerSweepUs'].items())
    bench_note = ''
    peers = record.get('peers', {})
    peer_note = ''
    if peers:
        peer_note = ('\n\n### ESPHome 与 Sendspin 端到端音量验证\n\n'
                     '每个协议单独启动 224 MiB 无网卡来宾。主机通过虚拟串口连接 C++ 卫星，'
                     '由 Go 网关转交 Rust 写入模拟声卡。三份程序的 SHA-256 与镜像一致。\n\n'
                     '| 协议 | 主机库 | 协商结果 | 协议端与双声道 |\n| --- | --- | --- | --- |\n')
        for name, data in peers.items():
            peer_note += (f"| [{name}]({link}/peer-{name}.log) | [{data['library']} {data['version']}]"
                          f"({link}/run-peer-{name}.log) | {data['profile']} | 通过 |\n")
        peer_note += ('\n从 33% 调至 27%，静音后恢复至 27%，再调至 53%。锁定控件后发送 91%，'
                      '协议端与双声道均保持 53%。解锁后调至 41%，本地设为 33% 后对端同步。'
                      '每轮恰有八条媒体记录，其中一条失败。未连接家庭 HA 或 Music Assistant，'
                      '尚需验证发现、原有实体绑定、真实播放及功放。')
    ram_note = ''
    if 'ramPair' in record:
        ram_note = ('\n\n### 普通 RAM 重复启动\n\n固定本版虚拟机内核，依次启动对照、候选、候选、对照、对照、候选根文件系统。'
                    '每次重新创建来宾。表内单位为 KiB。上面的单次验收数据独立保留。\n\n'
                    '| 固件 | 各次 MemAvailable | 中位数 | KWS PSS 中位数 | KWS RssAnon 中位数 |\n'
                    '| --- | --- | ---: | ---: | ---: |\n')
        for label, result in record['ramPair'].items():
            mid = result['median']
            runs = '、'.join(f"[{row['availableKiB']:,}]({link}/pair-ram-{label}-{n}.log)"
                            for n, row in enumerate(result['runs'], 1))
            ram_note += (f"| `{result['version']}` | {runs} | {mid['availableKiB']:,} | "
                         f"{mid['pssKiB']:,} | {mid['anonKiB']:,} |\n")
        if 'voicePssKiB' in record['ramPair']['current']['median']:
            ram_note += ('\n| 固件 | 三次语音卫星 PSS | PSS 中位数 | RssAnon 中位数 |\n'
                         '| --- | --- | ---: | ---: |\n')
            for result in record['ramPair'].values():
                mid = result['median']
                samples = '、'.join(f"{row['voicePssKiB']:,}" for row in result['runs'])
                ram_note += (f"| `{result['version']}` | {samples} | {mid['voicePssKiB']:,} | "
                             f"{mid['voiceAnonKiB']:,} |\n")
        ram_note += '\n文件映射仍会计入 PSS。整机可用内存还受缓存和启动时序影响，需在同一台 S1 上复测。'
    if 'mixerBench' in record:
        bench = record['mixerBench']
        bench_note = (f"[独立混音器压力测试]({link}/mixer-bench.log)只启动板控与虚拟声卡。预热后连续运行 100 轮，"
                      f"共 {bench['samples']:,} 个计时样本，P50 为 {bench['p50Us']} µs，P95 为 {bench['p95Us']} µs，"
                      f"最大 {bench['maxUs']:,} µs。每轮结束采样，PSS 最大 {bench['maxSampledPssKiB']:,} KiB，"
                      f"RSS 高水位 {bench['maxRssKiB']:,} KiB，匿名内存变化 {bench['anonDeltaKiB']:+,} KiB。"
                      f"压力测试前后均有 {bench['descriptors']} 个文件描述符，{bench['threads']} 个线程。"
                      f"随后空闲 {bench['idleSeconds']:.2f} 秒，进程 CPU 计数增加 {bench['idleTicks']} tick，"
                      f"折合单核平均占用 {bench['idleSingleCpuPct']:.5f}%。计数精度有限。")
    if 'webBench' in record:
        web = record['webBench']
        bench_note += (f"\n\n[网关并发测试]({link}/web-bench.log)对同一镜像重启网关三次，每轮并行读取状态、下载诊断和脚本，"
                       f"调节音量并验证读回。共 {web['samples']} 次网页 PUT，P50 为 {web['p50Us']:,} µs，"
                       f"P95 为 {web['p95Us']:,} µs，最大 {web['maxUs']:,} µs。网关 PSS 中位数在启动后为 "
                       f"{web['bootPssKiB']:,} KiB，负载结束一秒后为 {web['settledPssKiB']:,} KiB。"
                       "仅使用虚拟机回环地址和虚拟声卡，不启动语音服务。")
    budget = record['resources']
    resource_rows = [f"| [{name}]({link}/{name}.log) | {row['pssKiB']:,} | {row['threads']} | "
                     f"{row['p50Us']:,} | {row['p95Us']:,} | {row['maxUs']:,} |"
                     for name, row in budget['boots'].items()]
    scenarios = 10 + sum(key in record for key in ('trialMic', 'trialWatch', 'serviceTrial')) + len(peers)
    if 'badData' in record:
        scenarios += 2
    scenarios += len(record.get('serviceCold', {}))
    report = f"""# CMCC Speaker OS · CMCC-S1 候选版验收记录

`{candidate['version']}` · Linux `{candidate['kernel']}` · Buildroot `{buildroot}` · 测试开始于 {record['timestamp']}

**主机、ARM64 容器和 {scenarios} 个 QEMU 场景通过。实机启动和硬件验收待完成。** 本轮没有向音箱上传文件、发送控制命令或写入 NAND。完整清单见 [results.json]({link}/results.json)。

## 第一次试机

先使用 [禁用 NAND 的 RAM 镜像](trial/images/boot-ram.img)。内核没有 S1 NAND 驱动、UBI 和可加载模块。初始媒体和麦克风静音，取消媒体静音后的音量为 8%，关闭提示音，仅允许 USB 管理。普通 RAM 镜像仍可访问 NAND。两个 RAM 镜像都不能写进 boot 分区。

{record['usb']}

网页升级暂存至少需要 **{minimum:,} B（{minimum/(1<<20):.2f} MiB）**，已含 4 MiB 余量。`system.ubi` 距 98 MiB 分区上限还有 {build['files']['system.ubi']['headroom_bytes']/(1<<20):.2f} MiB。分区余量不能用于推断 `data` 暂存是否足够。

## 镜像与校验值

[常规镜像和设备树]({link}/images.log) · [试机镜像]({link}/trial-image.log) · [网页包]({link}/package.log) · [容量报告](report.json)

| 文件 | 字节 | MiB | SHA-256 |
| --- | ---: | ---: | --- |
{chr(10).join(rows)}

压缩内核 {build['kernel_gzip_bytes']:,} B，解压后 {build['kernel_bytes']:,} B。网页包中的 `system.ubifs` 与 `rootfs/rootfs.ubifs` 摘要一致，全部 {build['ubi_rootfs_blocks']} 个逻辑擦除块与 `system.ubi` 逐块相同。网页包使用 `upgrade/boot.img`，不能混用普通 `images/boot.img`。本地 SHA-256 用于完整性检查，不证明发布者身份。

### 新旧网页包的载荷对照

取两个已验包的 v3 清单中各载荷的字节数。`boot` 和 `system` 的分区大小保持不变，不能将二者差值折算为用户存储空间。

| 载荷 | `{old['version']}` 字节 | `{candidate['version']}` 字节 | 增减 KiB |
| --- | ---: | ---: | ---: |
{chr(10).join(size_rows)}

## 已通过的检查

- [目标树与协议]({link}/target.log) · {' · '.join(summary)}。{''.join(extra)}
- [ESPHome 音量与静音测试]({link}/voice.log)使用真实 C++ 程序和模拟网关。板端确认前不改变所报音量，写入失败保持上次状态。试机来宾另用合成 ESPHome 和 Sendspin 帧验证发送进程、Rust 记录与左右声道。尚未连接家庭 HA 和真实 Sendspin 服务。
- [Rust {record['rust']}]({link}/rust.log) 计算音量、保存最近 32 条事件，直接写入并读回 ALSA 控件。[Go]({link}/go.log) 保留状态提交、设置、网关、按键业务分发、播放接收器和诊断格式化。[101 个音量点]({link}/volume.log) 与旧版一致。[需求与 OpenAPI 示例]({link}/api.log)通过。
- 四组来宾均使用 Linux 虚拟声卡和镜像内的 softvol 插件。对照旧曲线独立读回两个声道，101 次私有套接字往返合计 {sweep}。计时包含 Rust 侧写入与读回，不含测试程序二次读回，不能推算实机延时。错卡、控件缺失、类型错误和锁定均被拒绝。两组试机还验证了服务暂停后请求方超时断开，恢复时保持 24% 音量和麦克风静音。该保护只覆盖写入前仍在排队的请求。{comparison}
- {ui_note}[Vue {vue} 遥控器]({link}/ui.log) [360 px]({link}/remote-360.png) 与 [1100 px]({link}/remote-1100.png) 检查拖动松手一次提交、键盘调节、静音恢复、失败不补发。浏览器使用模拟 API。
- [手机记录]({link}/events-360.png)和[桌面记录]({link}/events-1100.png)只按需读取。试机来宾逐条核对 `/api/v1/audio/events` 与实时诊断中的时间、按键时长、来源、音量和写入结果。普通 RAM 和模拟 NAND 中，验证未设置 PIN 时局域网和 USB 均可管理设备。
- 语音页在[手机]({link}/voice-360.png)和[桌面]({link}/voice-1100.png)显示语音状态与内存。麦克风[静音]({link}/muted-360.png)或读数无效时，浏览器不保留旧读数。开麦需确认。锁定混音器后接口返回 503，页面区分[硬件静音待确认]({link}/mic-pending-360.png)，失败时只读回状态。四组虚拟机还把 Rust 接口与 `/proc` 内存读数对照，覆盖静音、进程异常退出、残留 PID 与恢复。
- [sherpa-onnx {sherpa} 与 ESPHome]({link}/voice.log) 使用单实例和“和苗和苗”。静音与负例各 0 次命中，两次正例各 1 次。交替重置 64 次，检查 36 个实体、打断、连续对话、唤醒 ID 及异常重启。此处使用本地样本与模拟 HA 客户端。
- [USB 与加载保护]({link}/usb-tests.log) 验证错误目标、错误阶段和读回不一致时停止。传输测试仅使用模拟设备。
- [试机 RAM]({link}/trial.log)、[普通 RAM]({link}/ram.log)、[模拟 NAND]({link}/nand.log) 中 {len(record['installed'])} 个文件的 SHA-256 一致，包含 Rust、Go、C++、唤醒程序、运行库、模型、许可材料和网页资源。已比对实际回放程序和浏览器使用的文件。模拟语音启动与唤醒服务重启未引起主音量变化。普通 RAM 与模拟 NAND 还重启了 Go 网关，核对恢复到已保存的 24%，下一条绝对值命令成功设置到 37%。
- [256 MiB]({link}/trial.log) 和 [224 MiB]({link}/trial-224m.log) 试机均通过 Linux 虚拟按键回放。连续重启三次，确认 Rust 持有一个输入描述符，Go 未打开输入设备。过期按键和其他进程发送的 `K1` 无效。按住时移除设备，拒绝缺键设备，完整设备接入后自动恢复。两次麦克风按键使唤醒进程退出和重建。
- Rust 重启后锁定控件并请求 90%，网页和双声道均保持 24%，新历史记录为 `sserverd level=24->24 result=failed`。随后 `tr-volume` 恢复到 33%。注入语音阶段变化和短接触后音量保持 33%。长按加键期间注入 16 次重复，松开后只升至 42% 一次。另一次在播报时设为 40%，回到空闲后八条同值指令没有触发混音器写入。八次独立接触逐档升到 100%，再按加读回仍为满档，按减至 92%。现场 ADC 干扰与原机 HA 仍需单独排查。

{''.join(acoustic)}

## Rust 控制服务与音量响应

镜像内 `cmcc-sserverd` 为 {budget['rustBytes']:,} B。此次复核限制为 1 MiB、恢复唤醒后的单次 PSS 快照不超过 2 MiB、两个线程。每组使用独立的 101 次混音器往返样本，按升序取第 51 和 96 个数。表中耗时单位为微秒。计时不包含网页、Go 网关、按键等待或外部播放器。实机仍需测试持续负载、峰值和端到端延迟。

| 启动环境 | Rust PSS KiB | 线程 | P50 µs | P95 µs | 最大 µs |
| --- | ---: | ---: | ---: | ---: | ---: |
{chr(10).join(resource_rows)}

{bench_note}{peer_note}

## 可用内存与进程 PSS

单位为 KiB。来宾为四核 Cortex-A53、256 MiB、`{candidate['kernel']}-virt`。使用模拟采集和空播放设备，模拟 NAND 消耗来宾内存。未加载真实无线和全部接收器。不同运行间会有波动。

| 进程或指标 | 试机 RAM | 普通 RAM | 模拟 NAND |
| --- | ---: | ---: | ---: |
{chr(10).join(values)}

[224 MiB 缩减内存试机]({link}/trial-224m.log) 通过，在相同采样点可用 {memory['trial-224m']['MemAvailable']:,} KiB。该测试为板载预留内存和驱动留出余量。{ram_note}

### 麦克风静音与唤醒模型释放

两种试机均在静音状态启动，未加载模型。四种启动环境均验证两次静音后原进程已回收，解静音后仅启动一个实例。下表取同一次启动中第一次静音前后的 `MemAvailable`，当时 ALSA 控件被锁，软件静音仍生效。上表的进程 PSS 在稍后恢复唤醒时采集。文件缓存和其他进程也会影响可用内存的变化。

| 环境 | 唤醒运行 KiB | 静音 KiB | 增加 MiB |
| --- | ---: | ---: | ---: |
{chr(10).join(mute_rows)}

[ESPHome 客户端故障测试]({link}/voice.log) 模拟网关离线、混音器锁定、静音标志残留和回复字段类型错误。静音期间回放正例未产生语音请求。解静音失败时开关保持静音，故障解除并重新请求后才恢复唤醒。四种来宾还通过卫星本地命令验证了 C++ 数据报、Go 网关、Rust 写入及 ALSA 双通道读回。实际设备的按键响应、麦克风电路和恢复用时仍待测量。

{baseline_note}

## 独立 Recovery 兼容性

| Recovery 与网页包 | 验包 | 安装与恢复 |
| --- | --- | --- |
| 本版与本版 | [通过]({link}/recovery.log) | [通过]({link}/install.log) |
| 原版与本版 | [通过]({link}/recovery-old-recovery.log) | [通过]({link}/install-old-recovery.log) |
| 本版与原版 | [通过]({link}/recovery-old-package.log) | [通过]({link}/install-old-package.log) |

[原版网页包]({link}/previous.log) `{old['version']}`，Linux `{old['kernel']}`，SHA-256 `{hashes['previous_package']}`。原版 Recovery 镜像 SHA-256 `{hashes['previous_recovery']}`。

每次使用全新模拟 NAND。拒绝截断包和错误确认 ID，模拟写 boot 时工具不可用，检查升级请求与包仍保留。恢复工具后重试，校验 boot 与 system 读回、设置保留和请求清除。未模拟真实掉电或坏块。

## 上板待验

1. 确认 S1 自己的调试串口和可中断服务的时间。RAM 启动后先检查 USB 与静音状态，在 S1 控制台执行 `cmcc-s1-check`，再逐个验证五键、12 颗灯、四麦、功放与 TDM 回采。
2. 检查 Wi-Fi、蓝牙、HA 卫星、Sendspin 和播放器映射，测试播放中误唤醒与真人打断。核对按键、语音状态、音量命令来源与实际硬件写入。
3. 同机对比整机待机、播放与语音并发的内存、CPU 和掉帧，完成 24 小时稳定性检查。确认备份、暂存空间、救援路径并获得写入授权后再做 NAND 安装、冷启动和恢复测试。
"""
    pending = out / '.ACCEPTANCE.md.tmp'
    pending.write_text(report, encoding='utf-8')
    pending.replace(out / 'ACCEPTANCE.md')
    print('Verified:', out / 'ACCEPTANCE.md')
