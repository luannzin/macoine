# Patches

Changes to [reims-vgpu](https://github.com/steelbrain/reims-vgpu) and its QEMU that upstream does
not have yet, applied in [`series.txt`](series.txt)'s order by `scripts/build-runtime-linux.sh`.
Each one is meant to go upstream; one that upstream takes leaves the queue.

| Patch | What it does |
| :--- | :--- |
| `reims-ctl-small-page-mode.patch`, `qemu-small-page-mode.patch` | Below Linux 7.2 a udmabuf over large folios is malformed (reims-vgpu issue 185, kernel `5bf888673e0d`), and upstream refuses those kernels. With 4 KiB pages every folio offset is 0, so on 6.13 to 7.1 QEMU skips `MADV_COLLAPSE` and the device starts where every `shmem_enabled` is `never`/`deny` and no RAM is on hugetlbfs. `doctor` names the mode |
| `reims-ctl-virtio-discard-iothread.patch` | The virtio system disk passes TRIM (`discard=unmap`) and runs on its own iothread |
| `reims-ctl-linux-disk-io-uring.patch` | On Linux that disk skips the host's page cache (`cache.direct=on`, macOS caches its own disk) and runs on io_uring |

Licensing: see [`LICENSE`](LICENSE).
