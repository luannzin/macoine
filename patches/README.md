# 上游临时补丁队列与 PR 跟踪（Upstream Patch Queue）

本目录存放**尚未被上游合入的最小兼容性补丁**。补丁的应用顺序与作用仓库以 [`series.txt`](series.txt) 为唯一机器清单，CI（[`.github/workflows/build-runtime.yml`](../.github/workflows/build-runtime.yml)）与本地打包脚本（[`scripts/pack-runtime.ps1`](../scripts/pack-runtime.ps1)）均只读取该文件。

## 维护原则

1. **不长期维护 fork**：所有底层修复优先向上游仓库（[`steelbrain/reims-vgpu`](https://github.com/steelbrain/reims-vgpu) / [`steelbrain/qemu-reims-vgpu`](https://github.com/steelbrain/qemu-reims-vgpu)）提交 PR，目标是补丁队列清零。
2. **人工提 PR，冲突即停**：更新上游基线时由 [`scripts/apply-patch-series.ps1`](../scripts/apply-patch-series.ps1) 按顺序执行 `git apply --check`。已合入上游（反向检查通过）的补丁会自动跳过并开 Issue 提醒退役；遇到冲突时立刻中止构建，不自动改写补丁。
3. **文件格式约束**：所有 `.patch` 文件必须为 **无 BOM、LF 行尾**（由 `.gitattributes` 中的 `*.patch -text` 约束），避免 `git apply` 在 Windows 上失败。
4. **来源透明与协议兼容**：每个运行时包的 `manifest.json` 与 `patches/` 目录必须如实记录实际应用的全部补丁及哈希；本目录补丁不适用根目录的 Apache-2.0，而是遵循目标上游兼容协议（详见 [`patches/LICENSE`](LICENSE)）。

---

## 当前补丁清单

以下顺序与 [`series.txt`](series.txt) 保持一致：

| 补丁文件 | 目标仓库与路径 | 解决的问题 | 当前状态 |
| :--- | :--- | :--- | :--- |
| [`reims-vgpu-cargo-lock.patch`](reims-vgpu-cargo-lock.patch) | `reims-vgpu` (`Cargo.lock`) | 补齐 `metal2vulkan` 三个 crate 的 `source` 锁定信息，使源码包与实际 Cargo 构建逐字节一致 | 仅用于构建可复现；上游补齐 `Cargo.lock` 后删除 |
| [`reims-vgpu-win32-unicode-input.patch`](reims-vgpu-win32-unicode-input.patch) | `reims-vgpu` (`crates/reims-vgpu-window`) | 通过 `SDL_SetWindowsMessageHook` 在设置 `REIMS_GO_INPUT_URL`（仅限 `127.0.0.1`）时转发非物理按键的 `WM_CHAR`/`WM_UNICHAR`/`WM_IME_CHAR`，解决 Windows IME 与中文输入被吞 | 待编入 `alpha` 冒烟验证后提 PR |
| [`reims-vgpu-display-fixed-mode.patch`](reims-vgpu-display-fixed-mode.patch) | `reims-vgpu` (`crates/reims-vgpu-window`, `crates/reims-vgpu`) | 新增 `REIMS_VGPU_WINDOW_FIXED_MODE=1` 将全屏/窗口物理尺寸与客体渲染分辨率解耦，按 `scale * (guest_w / drawable_w)` 推导有效 DPI，并在帧尺寸与目标区域不一致时自动走线性采样 GPU 着色器缩放（支持 4K 全屏 1.5× 超采样 `5120×2880` HiDPI） | `git apply --check` 在 `3731afd9` 通过；待编入 `alpha` 真机验证后提 PR |
| [`reims-ctl-win32-random-bytes.patch`](reims-ctl-win32-random-bytes.patch) | `reims-vgpu` (`crates/reims-ctl/src/vm.rs`) | 修复 Windows 下打不开 `/dev/urandom` 时回退到低熵时间戳种子的缺陷，改用标准库 `RandomState`（底层调用 `ProcessPrng`）生成 MAC/ROM 随机字节 | `git apply --check` 通过；待编入 `alpha` 验证后提 PR |
| [`reims-ctl-virtio-discard-iothread.patch`](reims-ctl-virtio-discard-iothread.patch) | `reims-vgpu` (`crates/reims-ctl/src/qemu.rs`) | 为 VirtIO 系统盘补齐 `discard=unmap`（与 NVMe 一致透传客体 TRIM）并启用独立 `-object iothread,id=io0`，避免块完成回调与 QEMU 主循环争抢 | `git apply --check` 在 `3731afd9` 与上游 `main` 均通过；真机实测与休眠唤醒通过，暂留 `patches/` 待编入 `alpha` 验证后提 PR |
| [`reims-ctl-qcow2-l2-cache.patch`](reims-ctl-qcow2-l2-cache.patch) | `reims-vgpu` (`crates/reims-ctl/src/qemu.rs`) | 按 `qcow2` 文件头虚拟容量与簇大小计算全覆盖所需 `l2-cache-size`（上限 32 MiB，仅大于 8 MiB 默认值时追加），避免非 Linux 宿主默认 8 MiB 上限仅覆盖 64 GiB | `git apply --check` 在 `3731afd9` 与上游 `main` 均通过；128 GiB 镜像真机实测通过，暂留 `patches/` 待编入 `alpha` 验证后提 PR |
| [`qemu-whpx-win10-compat.patch`](qemu-whpx-win10-compat.patch) | `vendor/qemu` (`target/i386/whpx/whpx-all.c`) | 修复 Windows 10 19045 上两处 WHPX 必现崩溃（探测 TSC deadline 污染主分区、`WHvResetPartition` 未判空） | 已在 Win10 19045 真机验证并随稳定运行时发布；待提 PR |
| [`qemu-whpx-win10-startup-ipis.patch`](qemu-whpx-win10-startup-ipis.patch) | `vendor/qemu` (`target/i386/whpx/whpx-all.c`) | 在 Win10 开启 `kernel-irqchip` 且多核启动时经 `WHvRequestInterrupt` 转发 INIT/SIPI，避免 XNU 从核卡死（依赖上一项） | 8/12 核冷启动通过；客体软重启待验证，待提 PR |
| [`qemu-whpx-nested-virt-nonfatal.patch`](qemu-whpx-nested-virt-nonfatal.patch) | `vendor/qemu` (`target/i386/whpx/whpx-all.c`) | 部分 Win11 宿主设置嵌套虚拟化属性返回 `0x80370302` 时改为警告并清零特性位，保留 `kernel-irqchip=on` 加速（依赖前两项） | 待编入 `alpha` 并在 Win11 真机验证后提 PR |
| [`qemu-win32-coroutine-fiber-commit.patch`](qemu-win32-coroutine-fiber-commit.patch) | `vendor/qemu` (`util/coroutine-windows.c`) | 改用 `CreateFiberEx(64 KiB, 1 MiB, ...)` 将协程初始提交降至 1/16，并判空与检查 `IsThreadAFiber()`，避免高并发 I/O 时 `SwitchToFiber(NULL)` 崩溃 | `git apply --check` 通过；待编入 `alpha` 真机验证后提 PR |

---

## Linux runtime queue (`series-linux.txt`)

`scripts/build-runtime-linux.sh` applies [`series-linux.txt`](series-linux.txt), not `series.txt`.

| Patch | Target | What it fixes | Status |
| :--- | :--- | :--- | :--- |
| [`reims-ctl-small-page-mode.patch`](reims-ctl-small-page-mode.patch) | `reims-vgpu` (`crates/reims-ctl/src/runtime.rs`, `cli.rs`) | `reims-ctl` refuses every Linux below 7.2. The bug behind that floor (issue 185, kernel `5bf888673e0d`) needs guest RAM in large folios: with 4 KiB pages every udmabuf folio offset is 0. Below 7.2 it now starts a VM in small-page mode where every `shmem_enabled` is `never`/`deny` (Ubuntu's default), keeps 6.13 (KVM's floor), and `doctor` names the mode | Unit tests pass; to propose upstream |
| [`reims-ctl-virtio-discard-iothread.patch`](reims-ctl-virtio-discard-iothread.patch) | `reims-vgpu` (`crates/reims-ctl/src/qemu.rs`) | Shared with `series.txt`: the virtio system disk gets TRIM and its own I/O thread (measurements below, §7) | Applies on `3731afd9` with the small-page patch |
| [`qemu-small-page-mode.patch`](qemu-small-page-mode.patch) | `vendor/qemu` (`backends/hostmem.c`, `hw/display/reims-graphics-pci.c`, `util/cutils.c`) | Below 7.2 the memory backend skips `MADV_COLLAPSE` (which ignores the THP settings), and the device's realize accepts 6.13+ when shmem's THP is off and no RAM block is on hugetlbfs, with a warning | Built; to propose upstream |

---

## 待上游化 PR 证据摘要

### 1. `reims-vgpu-win32-unicode-input.patch`
- **目标**：`steelbrain/reims-vgpu`（`crates/reims-vgpu-window`：`native/windows.rs`、`native/sdl_thread/ui.rs`）
- **根因**：SDL3 窗口层未启用文本输入且仅转发 `0x04..=0xE7` 物理扫描码，扫描码为 0 的 `VK_PACKET` 及 `WM_CHAR`/`WM_UNICHAR`/`WM_IME_CHAR`（宿主机 IME、中文、语音与远程输入）全部被丢弃。
- **最小修复**：仅在检测到 `REIMS_GO_INPUT_URL`（限定回环地址）时挂接 `SDL_SetWindowsMessageHook` 异步转发非物理字符；对 `WM_CHAR` 按 `lParam` 硬件扫描码（`scan_code == 0`）过滤（不比对 `msg.time`，避免 `TranslateMessage` 写入当前 `GetTickCount()` 导致物理按键被二次转发），对物理键码路径零影响。

### 1b. `reims-vgpu-display-fixed-mode.patch`
- **目标**：`steelbrain/reims-vgpu`（`crates/reims-vgpu-window/src/env.rs`、`crates/reims-vgpu/src/graphics.rs`、`crates/reims-vgpu/src/graphics/sink.rs`）
- **根因**：上游 `WindowScreen::mode()` 始终以窗口/全屏物理像素作为唯一客体显示模式，`encode_shown` 对 `BGRA8` 表面默认走 1:1 blit 拷贝不缩放；在 4K 全屏下 macOS 仅提供 1×（3840×2160）和 2× HiDPI（1920×1080），无法渲染 1.5× 超采样（`5120×2880` 2× HiDPI 下采样至 4K，看起来像 `2560×1440`）。
- **最小修复**：新增可选环境变量 `REIMS_VGPU_WINDOW_FIXED_MODE=1`（默认关闭，对上游默认路径零影响），启用时 `WindowScreen::mode()` 保持上报配置分辨率并按 `host_scale * (guest_w / drawable_w)` 计算 `scale_120ths`；在 `sink.rs` 中当帧尺寸与绘制区域不一致时自动切换至已有的线性采样 `displayPresentFragment` GPU 着色器（含启动/恢复阶段原始 scanout 的暂存纹理缩放）。
- **实测状态**：已在 `3731afd9` 通过 `git apply --check`，待编入 `alpha` 运行时真机验证。

### 2. `reims-ctl-win32-random-bytes.patch`
- **目标**：`steelbrain/reims-vgpu`（`crates/reims-ctl/src/vm.rs:849-864`）
- **根因**：`random_bytes()` 在 `/dev/urandom` 不可用时退回 `纳秒时间 ^ (pid << 64)`。Windows 始终走此分支，导致新 VM 的 MAC 后 3 字节（OpenCore ROM）熵值极低且可预测。
- **最小修复**：改用标准库 `std::collections::hash_map::RandomState`（Windows 上基于 `ProcessPrng`）派生随机字节，不引入额外依赖。

### 3. `qemu-whpx-win10-compat.patch`
- **建议 PR 标题**：`whpx: probe TSC deadline on throwaway partition and guard WHvResetPartition`
- **目标**：`steelbrain/qemu-reims-vgpu`（`target/i386/whpx/whpx-all.c`）
- **影响环境**：Windows 10 22H2（Build 19045）启用 WHPX 的 x86-64 宿主。
- **根因**：
  1. `whpx_tsc_deadline_refused()`（`whpx-all.c:3211`）在正式分区上临时创建并删除 vCPU 0，导致随后 `whpx_init_vcpu()` 再次创建 vCPU 0 时 `WHvCreateVirtualProcessor` 必现 `E_INVALIDARG (0x80070057)`。
  2. `whpx_set_registers()`（`whpx-all.c:530`）直接调用 Win11 新增的 `WHvResetPartition` 未判空，Win10 上触发空指针崩溃（`0xc0000005`）。
- **最小修复**：在独立临时分区中完成 TSC deadline 探测并销毁；调用 `WHvResetPartition` 前判空。
- **实测证据**：已在 Windows 10 19045 真机通过多轮冷启动与桌面运行验证。

### 4. `qemu-whpx-win10-startup-ipis.patch`
- **建议 PR 标题**：`whpx: forward INIT/SIPI via WHvRequestInterrupt on legacy Windows 10 with kernel-irqchip`
- **目标**：`steelbrain/qemu-reims-vgpu`（`target/i386/whpx/whpx-all.c`，依赖补丁 3）
- **影响环境**：Windows 10 19045 开启 `kernel-irqchip=on` 的多核 macOS 客体。
- **根因**：Win10 内核态 APIC 仿真下，XNU 启动从核发出的第二次 SIPI 可能无法唤醒已 `HLT` 的从核，导致多核启动停住。
- **最小修复**：仅在 `whpx_is_legacy_os() && whpx_irqchip_in_kernel() && ms->smp.max_cpus > 1` 且宿主支持 `X64ApicInitSipiExitTrap` 时捕获 INIT/SIPI 并经 `WHvRequestInterrupt` 转发（忽略 INIT level deassert）。
- **实测证据**：Win10 19045 上 8 核与 12 核冷启动均通过 x2APIC、FileVault、SSH 与图形登录；纯补丁下客体软重启仍待进一步验证。

### 5. `qemu-whpx-nested-virt-nonfatal.patch`
- **建议 PR 标题**：`whpx: make nested virtualization property failure non-fatal`
- **目标**：`steelbrain/qemu-reims-vgpu`（`target/i386/whpx/whpx-all.c`，依赖补丁 3、4）
- **影响环境**：部分 Windows 11 宿主（如 24H2 / Home 或 Core Ultra 200 系列）。
- **根因**：`WHvGetCapability` 报告支持嵌套虚拟化，但设置 `WHvPartitionPropertyCodeNestedVirtualization` 返回 `hr=0x80370302`（`WHV_E_UNKNOWN_PROPERTY`）。原代码将其视为致命错误并中止启动，迫使退回 `kernel-irqchip=off`。
- **最小修复**：改为 `warn_report` 并清零 `Bank1.NestedVirtSupport`，保留 `kernel-irqchip=on` 加速。
- **实测状态**：宿主探测已复现该错误码；含补丁的运行时待真机编译冒烟验证。

### 6. `qemu-win32-coroutine-fiber-commit.patch`
- **建议 PR 标题**：`util/coroutine-windows: reserve 1 MiB stack with 64 KiB initial commit and check fiber creation`
- **目标**：`steelbrain/qemu-reims-vgpu`（`util/coroutine-windows.c`）
- **影响环境**：Windows 10 / 11 高并发磁盘 I/O 与 VA-API 显存提交叠加场景（如登录 Apple ID 触发 iCloud / Spotlight 并发读盘与硬解）。
- **根因**：`qemu_coroutine_new()`（`coroutine-windows.c:78`）调用 `CreateFiber(1 MiB, ...)` 预提交整块 1 MiB 协程栈，提交内存吃紧时返回 `NULL` 且未判空，进入 `SwitchToFiber(NULL)` 触发 `0xc0000005`（读 `0x10`）；`qemu_coroutine_self()` 未检查线程是否已是 Fiber。
- **最小修复**：改用 `CreateFiberEx(64 * 1024, COROUTINE_STACK_SIZE, 0, ...)` 将初始提交降为 64 KiB；用 `IsThreadAFiber()` 复用已有 Fiber；对 `NULL` 打印 `GetLastError()` 并显式 `abort()`。
- **实测状态**：已通过 `git apply --check`，待编入 `alpha` 运行时真机验证。

### 7. `reims-ctl-virtio-discard-iothread.patch`
- **建议 PR 标题**：`reims-ctl: enable discard=unmap and dedicated iothread on VirtIO system disk`
- **目标**：`steelbrain/reims-vgpu`（`crates/reims-ctl/src/qemu.rs`）
- **影响环境**：使用 VirtIO 系统盘控制器的 macOS 26 虚拟机（Windows WHPX 与 Linux KVM）。
- **根因**：`q35()` 的 `DiskController::Virtio` 分支未追加 `discard=unmap`（导致客体 TRIM 被丢弃，与 NVMe 分支不一致），且块处理与图形/事件共享 QEMU 主循环。
- **最小修复**：在 `DiskController::Virtio` 分支追加 `discard=unmap` 与 `-object iothread,id=io0`，并在 `virtio-blk-pci` 上设置 `iothread=io0`，同步更新同文件单元测试。
- **实测证据**（Windows 10 19045 WHPX + i7-12700K + NVMe SSD + macOS 26.7.3，128 GiB / 54 GiB 已分配，每项 5 轮客体冷缓存 `sudo purge`）：
  - 消融对照（纯 VirtIO 无 `iothread` vs VirtIO + `iothread`）：启用 `iothread` 使 `read-rand` 降 22.3%（297.8 → 231.5 ms）、`create-fullfsync` 降 14.6%（7,723 → 6,597 ms）、`rand-read-large` 降 14.2%（1,222 → 1,049 ms）、`inc-make` 降 11.5%（2,488 → 2,203 ms）。
  - 对比 NVMe 基线：`read-rand` 降 19.3%（286.9 → 231.5 ms）、`rand-read-large` 冷/热分别降 15.5% / 36.5%（1,242 → 1,049 ms / 1,624 → 1,032 ms）、`create-fullfsync` 降 7.5%（7,132 → 6,597 ms）；休眠唤醒与校验写入通过。

### 8. `reims-ctl-qcow2-l2-cache.patch`
- **建议 PR 标题**：`reims-ctl: size qcow2 l2-cache-size from image header (up to 32 MiB)`
- **目标**：`steelbrain/reims-vgpu`（`crates/reims-ctl/src/qemu.rs`）
- **影响环境**：Windows / macOS 非 Linux 宿主上虚拟容量大于 64 GiB（64 KiB 簇）的 `qcow2` 系统盘。
- **根因**：QEMU 在非 Linux 宿主将默认 L2 缓存上限设为 8 MiB（Linux 为 32 MiB），128 GiB 镜像全覆盖需 16 MiB，超出 64 GiB 范围的随机访问产生额外 L2 未命中。
- **最小修复**：仅当磁盘为 `qcow2` 且本地可读有效头时，读取虚拟容量与 `cluster_bits` 计算 `virtual_size / cluster_size * 8` 向上取整至 MiB（上限 32 MiB），大于 8 MiB 时追加 `,l2-cache-size={mib}M`；不存在文件时静默忽略，不影响现有单元测试。
- **实测证据**（128 GiB 镜像 16 MiB L2 缓存）：`rand-read-large`（热缓存）QEMU 块层平均读延迟从 128.5 μs 降至 70.6 μs（-45.1%），端到端耗时从 1,623.6 ms 降至 1,498.7 ms（-7.7%），仅增加 8 MiB 内存占用且无稳定性风险。

---

## 关注中的上游 PR 与演进

跟踪仓库：[`steelbrain/reims-vgpu`](https://github.com/steelbrain/reims-vgpu) 与 [`steelbrain/reims-util`](https://github.com/steelbrain/reims-util)。

| 上游方向 / PR | 价值与影响 | 合入后的跟进动作 |
| :--- | :--- | :--- |
| `#153` 图形呈现 | Windows NVIDIA MAILBOX/FIFO 首帧优化，改善高帧率与首帧延迟 | 随每日 `alpha` 构建进入冒烟验证 |
| `#152` 平台层 | 原生 Windows Vulkan 后端，降低图形适配开销 | 升级运行时并对比帧率与稳定性 |
| `#107` 图形内存 | 采样纹理回读就地消费，减少内存拷贝 | 随运行时升级纳入 |
| `#123` 窗口体验 | `Ctrl+Alt+Enter` 运行中热切全屏 | 同步界面快捷键提示 |
| `#172` 窗口体验 | Windows 拖动窗口动态贴合，消除缩放黑边 | 验证多显示器与高 DPI 缩放 |
| `Win → Command` | 自由指针模式下 Windows 键映射 macOS Command | 合入后移除前端相关提示 |
| `reims-util` 语言参数 | 支持 `opencore --lang` 并在重建 OpenCore 时保留 `prev-lang:kbd` | 合入后可逐步简化本仓 `internal/opencore` 补丁重写 |

---

## 补丁退役检查表

当上游合入等价修复（每日构建会自动跳过该补丁并开 Issue 提醒）后，按以下步骤清理：

1. 删除 `patches/` 下对应的 `.patch` 文件，并同步更新 [`series.txt`](series.txt) 与本文件。
2. 等待次日定时构建或手动触发 [`.github/workflows/build-runtime.yml`](../.github/workflows/build-runtime.yml) 产出新的 `alpha` 运行时。
3. 在真实宿主运行 [`scripts/smoke-runtime.ps1`](../scripts/smoke-runtime.ps1) 完成冒烟并人工确认后，将对应 Release 升级为 `stable`。
