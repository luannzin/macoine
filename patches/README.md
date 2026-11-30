# Patches

Changes to [reims-vgpu](https://github.com/steelbrain/reims-vgpu) and its QEMU that upstream does
not have yet, applied in [`series.txt`](series.txt)'s order by `scripts/build-runtime-linux.sh`.
Each one is meant to go upstream; one that upstream takes leaves the queue.

| Patch | What it does |
| :--- | :--- |
| `reims-ctl-small-page-mode.patch`, `qemu-small-page-mode.patch` | Below Linux 7.2 a udmabuf over large folios is malformed (reims-vgpu issue 185, kernel `5bf888673e0d`), and upstream refuses those kernels. With 4 KiB pages every folio offset is 0, so on 6.13 to 7.1 QEMU skips `MADV_COLLAPSE` and the device starts where every `shmem_enabled` is `never`/`deny` and no RAM is on hugetlbfs. `doctor` names the mode |
| `reims-ctl-virtio-discard-iothread.patch` | The virtio system disk passes TRIM (`discard=unmap`) and runs on its own iothread |
| `reims-ctl-linux-disk-io-uring.patch` | On Linux that disk skips the host's page cache (`cache.direct=on`, macOS caches its own disk) and runs on io_uring |
| `reims-ctl-gib-pages.patch` | Guest RAM goes on the host's free 1 GiB huge pages (`hugepagesz=1G hugepages=N` at boot) where they hold all of it: one TLB entry a GiB, no `MADV_COLLAPSE` |
| `reims-ctl-linux-passt.patch` | The network is passt's where `passt` is on the PATH, in place of SLIRP, with the SSH port forwarded the same way. Over passt's socket, not vhost-user: passt 2026-01-20 (Ubuntu 26.04's) dies as vhost-user's QEMU connects |

Licensing: see [`LICENSE`](LICENSE).
