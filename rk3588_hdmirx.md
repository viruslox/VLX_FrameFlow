# RK3588 Full Hardware & HDMI-RX Enablement (Vanilla Debian `arm64`, EDK2 UEFI + GRUB2)

Target: any RK3588/RK3588S board with mainline DTS support — verified end-to-end
on both **Radxa ROCK 5T** (`rk3588-rock-5t.dtb`) and **Xunlong Orange Pi 5 Plus**
(`rk3588-orangepi-5-plus.dtb`) running vanilla Debian `forky/sid` (`testing` +
`experimental`), kernel **`7.4~rc4-1~exp1`**, Mesa `26.2.7`.

> **Why a clean `.deb` kernel rebuild instead of out-of-tree modules?**
> On mainline Linux 7.4, the RK3588 Device Trees (`rk3588-rock-5t.dtb` and
> `rk3588-orangepi-5-plus.dtb`) already wire HDMI-IN (`hdmi_receiver@fdee0000`
> with 160 MiB CMA), the 3-core NPU (`npu@fdab0000/fdac0000/fdad0000`), HDMI-CEC,
> and onboard audio codecs (`es8316` / `es8388`). The **only** reason these
> peripherals stay inactive on stock Debian `arm64` is a small set of disabled
> `.config` options.
>
> Building a proper Debian `.deb` package (`bindeb-pkg`) from Debian's own
> `linux-source-*` — entirely as an unprivileged user — avoids fragile out-of-tree
> `vermagic` hacks, avoids kernel taint, enables built-in options like HDMI-CEC
> and DisplayPort (`=y`) that cannot be built out-of-tree, keeps stock Debian
> kernels intact in GRUB as fallback, and produces a **single reusable `.deb`**
> that works across both the Rock 5T and Orange Pi 5 Plus.

---

## 1. Reference Boot Stack (Recommended)

For a clean, standard, bloatware-free system on RK3588 SBCs, use the standard
UEFI + vanilla Debian `arm64` boot flow rather than vendor OS images:

1. **UEFI Firmware ([edk2-porting/edk2-rk3588](https://github.com/edk2-porting/edk2-rk3588)):**
   - **Orange Pi 5 Plus:** flash `orangepi-5-plus_UEFI_Release_*.img` to SPI NOR (or SD/eMMC).
   - **Radxa ROCK 5T:** `edk2-rk3588` does not publish a separate `rock-5t` image; use **`rock-5b-plus` (`rock-5bplus_UEFI_Release_*.img`)** for UEFI bootstrap, and load the mainline `rk3588-rock-5t.dtb` via GRUB2 (Section 5) so Linux gets the exact Rock 5T hardware description.
   - In the EDK2 menu (`Escape` at boot → `Device Manager` → `Rockchip Platform Configuration` → `ACPI / Device Tree`), set configuration mode to **Device Tree** so GRUB2 can pass the mainline kernel DTB.
2. **OS & Bootloader:** Install **vanilla Debian `arm64`** (standard official Debian `netinst` ISO) with **GRUB2 (`grub-efi-arm64`)** and `u-boot-efi-dtb` (or the postinst hook in Section 5).

---

## 2. Missing `.config` Options in Stock Debian `arm64` (Verified on 7.4~rc4)

Auditing `/boot/config-7.4-arm64` against the live Device Trees of both boards
identified **8 mainline RK3588 options** left disabled in stock Debian:

| Kconfig symbol | Value | Hardware enabled | Verified on |
|---|---|---|---|
| `CONFIG_VIDEO_SYNOPSYS_HDMIRX` | `=m` | **HDMI-IN (RX)** (`snps_hdmirx`, up to 4K@60, + `/dev/cec2`) | Rock 5T, Orange Pi 5 Plus |
| `CONFIG_DRM_ACCEL_ROCKET` | `=m` | **NPU RK3588** (3 cores, 6 TOPS, `/dev/accel/accel0`) | Rock 5T, Orange Pi 5 Plus |
| `CONFIG_DRM_DW_HDMI_QP_CEC` | `=y` | **HDMI-CEC** on HDMI0 & HDMI1 (`/dev/cec0`, `/dev/cec1`) | Rock 5T, Orange Pi 5 Plus |
| `CONFIG_SND_SOC_ES8328_I2C` | `=m` | **ES8388 analog audio** (playback + capture, fixes `asoc-simple-card` deferred probe) | Orange Pi 5 Plus *(Rock 5T uses `es8316`, already enabled)* |
| `CONFIG_ROCKCHIP_DW_DP` | `=y` | **DisplayPort / USB-C DP Alt-Mode** (`dw_dp`) | Compiled in `drm` |
| `CONFIG_ROCKCHIP_DW_MIPI_DSI2` | `=y` | **MIPI DSI2** (`dw_mipi_dsi2`) | Compiled in `drm` |
| `CONFIG_PHY_ROCKCHIP_SAMSUNG_DCPHY` | `=m` | **Samsung MIPI D-PHY / C-PHY** | Compiled |
| `CONFIG_VIDEO_ROCKCHIP_CIF` | `=m` | **MIPI CSI / VICAP** camera interface | Compiled |
| `CONFIG_CAN_ROCKCHIP_CANFD` | `=m` | **CAN-FD** controllers | Compiled |

*(Already enabled out-of-the-box in stock Debian 7.4 `arm64`: Mali-G610 `panthor`, VOP2 + 2× HDMI 2.1 `dw_hdmi_qp`, `rkvdec` HEVC/H.264 decode, `hantro-vpu` H.264/MPEG-2/VP8/AV1 decode + `vepu121` JPEG encode, `rockchip-rga` RGA3+RGA2, 2× RTL8125B 2.5GbE `r8169`, RTL8852BE Wi-Fi 6 `rtw89` + BT `btusb`, `fusb302` USB-C PD, eMMC HS400+CQE, SPI NOR, PCIe Gen3, KVM VHE, ES8316 audio.)*

---

## 3. Native Kernel Build & `.deb` Packaging (As Unprivileged User)

All compilation and `.deb` packaging runs **entirely as a normal user** (native
8-core build on RK3588 takes ~50–60 minutes the first time, ~2–3 minutes for
incremental rebuilds, ~65 °C with PWM fan). Only prerequisite installation and
final package installation require `root`.

### 3.1 Build prerequisites (run once as `root`)

```bash
apt install build-essential bc bison flex libssl-dev dpkg-dev debhelper fakeroot rsync kmod xz-utils zstd
```

### 3.2 Download and extract Debian kernel source (as normal user)

Set `<KVER>` to the running Debian kernel (e.g. `7.4-arm64`) and `<KVER_MAJOR>`
to its major.minor (e.g. `7.4`):

```bash
KVER=$(uname -r)
KVER_MAJOR=$(echo "$KVER" | cut -d. -f1,2 | cut -d- -f1)

mkdir -p ~/rk3588-kernel-build && cd ~/rk3588-kernel-build
apt-get download "linux-source-${KVER_MAJOR}"
dpkg-deb -x linux-source-${KVER_MAJOR}_*.deb pkg_extract
tar -xf pkg_extract/usr/src/linux-source-${KVER_MAJOR}.tar.xz
cd "linux-source-${KVER_MAJOR}"
```

### 3.3 Configure `.config` (as normal user)

Start from Debian's exact `/boot/config-$KVER`, clear Debian signing key paths,
disable DWARF/BTF debug info (avoids a 10+ GB `-dbg` package and `libelf-dev`
requirement), set a distinct `LOCALVERSION` so stock Debian kernels remain in
GRUB as fallback, and enable all RK3588 options:

```bash
cp "/boot/config-${KVER}" .config

./scripts/config \
  --set-str CONFIG_LOCALVERSION "-rk3588-full" \
  --set-str CONFIG_SYSTEM_TRUSTED_KEYS "" \
  --set-str CONFIG_SYSTEM_REVOCATION_KEYS "" \
  --disable CONFIG_DEBUG_INFO \
  --enable  CONFIG_DEBUG_INFO_NONE \
  --disable CONFIG_DEBUG_INFO_DWARF_TOOLCHAIN_DEFAULT \
  --disable CONFIG_DEBUG_INFO_BTF \
  --disable CONFIG_DEBUG_INFO_BTF_MODULES \
  --module  CONFIG_VIDEO_SYNOPSYS_HDMIRX \
  --module  CONFIG_DRM_ACCEL_ROCKET \
  --enable  CONFIG_DRM_DW_HDMI_QP_CEC \
  --module  CONFIG_SND_SOC_ES8328_I2C \
  --enable  CONFIG_ROCKCHIP_DW_DP \
  --enable  CONFIG_ROCKCHIP_DW_MIPI_DSI2 \
  --module  CONFIG_PHY_ROCKCHIP_SAMSUNG_DCPHY \
  --module  CONFIG_VIDEO_ROCKCHIP_CIF \
  --module  CONFIG_CAN_ROCKCHIP_CANFD

make olddefconfig

# Verify all target options stayed enabled:
grep -E '^(CONFIG_LOCALVERSION|CONFIG_VIDEO_SYNOPSYS_HDMIRX|CONFIG_DRM_ACCEL_ROCKET|CONFIG_DRM_DW_HDMI_QP_CEC|CONFIG_SND_SOC_ES8328_I2C|CONFIG_ROCKCHIP_DW_DP|CONFIG_ROCKCHIP_DW_MIPI_DSI2|CONFIG_PHY_ROCKCHIP_SAMSUNG_DCPHY|CONFIG_VIDEO_ROCKCHIP_CIF|CONFIG_CAN_ROCKCHIP_CANFD|CONFIG_DEBUG_INFO_NONE)' .config
```

### 3.4 Build `.deb` packages (as normal user)

```bash
# DPKG_FLAGS=-d skips dpkg-checkbuilddeps for optional libelf-dev (not needed with CONFIG_DEBUG_INFO_NONE=y)
make -j$(nproc) bindeb-pkg KDEB_PKGVERSION="7.4~rc4-1~rk3588.2" DPKG_FLAGS=-d
```

This produces ready-to-install packages in `~/rk3588-kernel-build/`:
- `linux-image-7.4.0-rc4-rk3588-full_<ver>_arm64.deb` (~85 MB, includes all modules **and** both `rk3588-rock-5t.dtb` and `rk3588-orangepi-5-plus.dtb`)
- `linux-headers-7.4.0-rc4-rk3588-full_<ver>_arm64.deb` (~9 MB)
- `linux-libc-dev_<ver>_arm64.deb` — **do not install** (keep Debian's stock `linux-libc-dev`).

---

## 4. Installation (Direct `dpkg` or Local APT Repository)

### Option A: Direct installation (as `root`)

```bash
dpkg -i \
  linux-image-7.4.0-rc4-rk3588-full_*_arm64.deb \
  linux-headers-7.4.0-rc4-rk3588-full_*_arm64.deb
```

### Option B: Manage via `local-apt-repository` (recommended across multiple boards, as `root`)

If you use Debian's `local-apt-repository` package (`/etc/apt/sources.list.d/local-apt-repository.sources` pointing to `/srv/local-apt-repository` / `/var/lib/local-apt-repository/`):

```bash
# Install once if not present:
apt install local-apt-repository

# Drop only linux-image and linux-headers .deb files into the local repo:
cp linux-image-7.4.0-rc4-rk3588-full_*_arm64.deb \
   linux-headers-7.4.0-rc4-rk3588-full_*_arm64.deb \
   /srv/local-apt-repository/

# Refresh and install via standard APT:
apt update
apt install linux-image-7.4.0-rc4-rk3588-full linux-headers-7.4.0-rc4-rk3588-full
```

### Non-root GPU & NPU permissions (as `root`)

Both `/dev/dri/renderD128` (Mali-G610 `panthor`) and `/dev/accel/accel0` (NPU
`rocket`) are owned by `root:render`. Add your regular user to the `render`
group (example for `frameflow`):

```bash
usermod -aG render frameflow
```

*(Takes effect on next login/reboot.)*

---

## 5. Device Tree & Boot Chain

Verify that the running kernel loaded the **mainline OS DTB** (not EDK2's
built-in DTB):

```bash
tr -d '\0' < /proc/device-tree/model; echo
find /sys/firmware/devicetree/base -iname "*hdmi_receiver*"
```

If empty or showing the wrong board model (e.g. `ROCK 5 Model B Plus` on a
Rock 5T), configure GRUB2 to load the mainline `.dtb` explicitly.

### Case A (Recommended): EDK2 UEFI + GRUB2 on Vanilla Debian `arm64`

`GRUB_DEVICETREE` in `/etc/default/grub` is a no-op on stock Debian
`grub-efi-arm64` unless wired by a `/etc/grub.d/` script.

1. Keep `/boot/efi/dtb/rockchip/*.dtb` synced on every kernel install (either
   via Debian's `u-boot-efi-dtb` package or with this postinst hook, as `root`):

```bash
cat > /etc/kernel/postinst.d/zz-sync-rk3588-dtb << 'EOF'
#!/bin/sh
set -e
KVER="$1"
if [ -d "/usr/lib/linux-image-$KVER/rockchip" ] && mountpoint -q /boot/efi; then
    mkdir -p /boot/efi/dtb/rockchip
    cp -f /usr/lib/linux-image-"$KVER"/rockchip/*.dtb /boot/efi/dtb/rockchip/
fi
EOF
chmod +x /etc/kernel/postinst.d/zz-sync-rk3588-dtb
```

2. Add `/etc/grub.d/09_devicetree` (as `root`, setting `BOARD_DTS` to
   `rk3588-rock-5t` or `rk3588-orangepi-5-plus`):

```bash
BOARD_DTS=rk3588-rock-5t
#BOARD_DTS=rk3588-orangepi-5-plus
ESP_UUID=$(findmnt -n -o UUID /boot/efi)

cat > /etc/grub.d/09_devicetree << EOF
#!/bin/sh
exec tail -n +3 \$0
search --no-floppy --fs-uuid --set=dtbroot $ESP_UUID
devicetree (\$dtbroot)/dtb/rockchip/$BOARD_DTS.dtb
EOF
chmod +x /etc/grub.d/09_devicetree
update-grub
grep -A3 devicetree /boot/grub/grub.cfg
reboot
```

### Case B: U-Boot with `extlinux` (`/boot/extlinux/extlinux.conf`)

Ensure your boot entry includes `fdtdir /usr/lib/linux-image-<KVER>/` or
`fdt /usr/lib/linux-image-<KVER>/rockchip/<BOARD_DTS>.dtb`.

---

## 6. Verification & HDMI-IN Usage

### 6.1 Verify all newly enabled subsystems

```bash
uname -a
# Expected: 7.4.0-rc4-rk3588-full

# 1. HDMI-IN (snps_hdmirx) & VPU/RGA V4L2 devices
v4l2-ctl --list-devices
dmesg | grep -iE 'hdmirx|rocket|cec'

# 2. NPU (3 cores)
ls -la /dev/accel/accel0

# 3. HDMI-CEC (HDMI0 OUT, HDMI1 OUT, HDMI IN)
ls -la /dev/cec*

# 4. Audio (HDMI0, HDMI1 + ES8316 on Rock 5T / ES8388 Analog on Orange Pi 5 Plus)
aplay -l
arecord -l

# 5. GPU render access as regular user (after usermod -aG render)
eglinfo -B | head -n 20
```

### 6.2 HDMI-IN (`snps_hdmirx`) verified capabilities & EDID setup

- **Device node:** `/dev/video*` numbering shifts across reboots — always
  resolve dynamically by platform bus (`platform:fdee0000.hdmi_receiver`) or
  `/dev/v4l/by-path/`.
- **Supported resolutions:** `640×480` up to **`4096×2160` (4K DCI) @ 60 Hz**
  (pixel clock **20–600 MHz**, HDMI 2.0, progressive & interlaced, 25 standard
  CTA-861 DV timings including `720p`, `1080i/p`, `3840×2160p@60`, `4096×2160p@60`).
- **Supported pixel formats** (auto-selected from incoming HDMI colorspace):
  - `BGR3` (24-bit BGR, for RGB input)
  - `NV12` (YUV 4:2:0)
  - `NV16` (YUV 4:2:2)
  - `NV24` (YUV 4:4:4)

To load a standard HDMI 2.0 4K60 EDID and lock onto an active HDMI source:

```bash
DEV=$(v4l2-ctl --list-devices | awk '/snps_hdmirx/{getline; gsub(/^[ \t]+/,""); print}')

# Advertise 4K60 EDID to the HDMI source
v4l2-ctl -d "$DEV" --set-edid=type=hdmi-4k-600mhz

# Once a source is connected, query and apply detected DV timings
v4l2-ctl -d "$DEV" --query-dv-timings
v4l2-ctl -d "$DEV" --set-dv-bt-timings query
v4l2-ctl -d "$DEV" --all
```

---

## 7. Board-Specific Notes

- **Radxa ROCK 5T (`KidoSaori`):**
  - Uses `edk2-rk3588` `rock-5bplus` UEFI + `rk3588-rock-5t.dtb`.
  - Analog audio codec is **ES8316** (`CONFIG_SND_SOC_ES8316`, already in stock Debian).
  - `i2c@feac0000/usb-typec@22` (`fusb302`) has `status = "fail"` in upstream DTS (board is powered via 12V DC barrel jack).
  - If using RTL8852BE Wi-Fi 6 in AP mode, `/etc/modprobe.d/rtw89.conf` (`disable_aspm_l1=y`, `disable_aspm_l1ss=y`, `disable_clkreq=y`, `disable_ps_mode=y`) ensures rock-solid stability.
  - Note: `iommu=soft` on the kernel cmdline is ignored on `arm64` (`arm-smmu-v3` and `swiotlb` are already active) and can be removed from `/etc/default/grub`.
- **Orange Pi 5 Plus (`HibariOzora`):**
  - Uses `edk2-rk3588` `orangepi-5-plus` UEFI + `rk3588-orangepi-5-plus.dtb`.
  - Analog audio codec is **ES8388** (`everest,es8388`, `7-0011`), enabled by `CONFIG_SND_SOC_ES8328_I2C=m` → `card 2: Analog` (playback + capture).
  - USB-C PD (`fusb302` at `6-0022`) works out of the box (`/sys/class/typec/port0`).
  - M.2 NVMe slot supports **PCIe Gen3 ×4** (vs 2× PCIe Gen3 ×2 on Rock 5T).
