<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/header/graph.svg?title=Scanner+Wi-Fi&subtitle=Camera-free+Wi-Fi+presence+and+motion+sensing+in+pure+Go&logo=go&align=left&mode=dark" /><img alt="Scanner Wi-Fi" src="https://shieldcn.dev/header/graph.svg?title=Scanner+Wi-Fi&subtitle=Camera-free+Wi-Fi+presence+and+motion+sensing+in+pure+Go&logo=go&align=left&mode=light" /></picture>
</p>

<p align="center"><b>English</b> · <a href="README.md">Português (BR)</a></p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/stars/BGLuis/scanner-wifi.svg?variant=secondary&size=sm&mode=dark" /><img alt="GitHub Stars" src="https://shieldcn.dev/github/stars/BGLuis/scanner-wifi.svg?variant=secondary&size=sm&mode=light" /></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/forks/BGLuis/scanner-wifi.svg?variant=secondary&size=sm&mode=dark" /><img alt="GitHub Forks" src="https://shieldcn.dev/github/forks/BGLuis/scanner-wifi.svg?variant=secondary&size=sm&mode=light" /></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/watchers/BGLuis/scanner-wifi.svg?variant=secondary&size=sm&mode=dark" /><img alt="Watchers" src="https://shieldcn.dev/github/watchers/BGLuis/scanner-wifi.svg?variant=secondary&size=sm&mode=light" /></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/contributors/BGLuis/scanner-wifi.svg?theme=emerald&size=sm&mode=dark" /><img alt="Contributors" src="https://shieldcn.dev/github/contributors/BGLuis/scanner-wifi.svg?theme=emerald&size=sm&mode=light" /></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/license/BGLuis/scanner-wifi.svg?variant=ghost&size=sm&mode=dark" /><img alt="License" src="https://shieldcn.dev/github/license/BGLuis/scanner-wifi.svg?variant=ghost&size=sm&mode=light" /></picture>
</p>

<p align="center">
  <img alt="Go" src="https://shieldcn.dev/badge/Language-Go-00ADD8.svg?logo=go&variant=branded&size=sm" />
  <img alt="Linux" src="https://shieldcn.dev/badge/OS-Linux-FCC624.svg?logo=linux&variant=branded&size=sm" />
  <img alt="IEEE 802.11" src="https://shieldcn.dev/badge/Standard-IEEE_802.11-00629B.svg?logo=ieee&variant=branded&size=sm" />
</p>

# 📖 About

`scanner-wifi` is a **pure Go** CLI (standard library only, no `cgo`, `libpcap`, or `iw`) for passive **presence** and **motion** detection using a Linux Wi-Fi adapter in monitor mode, without cameras or firmware patches.

It talks directly to `nl80211` (over generic Netlink) and captures frames through `AF_PACKET`/`SOCK_RAW`:

- **Radiotap parser** with natural alignment and per-chain RF signal extraction (`ChainSignals`).
- **IEEE 802.11 parser** (supporting `Order=1` / HT Control and `NDPA`) and **BFI** (*Compressed Beamforming Feedback*) decoder for **VHT (802.11ac)** and **HE (802.11ax)**.
- **3-state detector** (`IDLE`, `PRESENCE`, and `MOTION`) with `100 ms` bucket resampling, Hampel filter (`window=5`), default `1s` sliding window (`PresenceWindow=500ms`), inter-chain RSSI differential (`c0 - c1`) to reduce AGC jumps, parallel `bfi+rssi` fusion, anti-chattering hysteresis, and immediate output on state transitions.
- **Privacy:** `probe` reports only aggregate counters and beacon BSSIDs; `sense` filters by the target `-bssid` and does not store payloads.

> Full technical feasibility report, real RF measurements, and limitations (in Portuguese): [docs/reports/WIFI-SENSING-RADAR.md](docs/reports/WIFI-SENSING-RADAR.md).

# 📋 Motivation

Experiment with camera-free presence and motion detection using Go and nl80211/Radiotap.

# 💻 Getting Started

### Requirements

- [Go](https://go.dev/dl/) 1.27.5
- [Linux](https://www.kernel.org/) with a monitor-mode-capable Wi-Fi interface (`nl80211`)

### Installation

1. Clone the repository:

   ```sh
   git clone https://github.com/BGLuis/scanner-wifi.git
   ```

2. Enter the project directory:

   ```sh
   cd scanner-wifi
   ```

3. Run the tests and build the binary:

   ```sh
   go test -v -race ./...
   go vet ./...
   go build -o bin/scanner-wifi ./cmd/scanner-wifi
   ```

### Usage

#### 1. Inspect the adapter (no `sudo`, no `iw`)

```sh
./bin/scanner-wifi info -iface wlan0
```

#### 2. Probe whether your router/clients emit BFI frames (requires `sudo`)

If NetworkManager interferes with switching to monitor mode, release the interface first (use a secondary interface so you do not drop your active connection):

```sh
sudo nmcli device set wlan0 managed no
sudo ./bin/scanner-wifi probe -iface wlan0 -channel 48 -width 80 -bssid <ROUTER_BSSID> -duration 30s
```

#### 3. Real-time presence and motion detection

```sh
sudo ./bin/scanner-wifi sense -iface wlan0 -channel 48 -width 80 -bssid <ROUTER_BSSID> -delay 10s -calibrate 10s -window 1s -interval 500ms -k 3.5 -mode auto
```

Key `sense` flags:

- `-delay 10s`: countdown (with `\a` bell) to leave the room before empty-room calibration.
- `-beacons-only`: restricts RSSI sampling to AP beacons (~10 Hz, fixed TX power, free of beamforming jumps from data bursts). Enabled **by default** when `-tx` matches `-bssid`; pass `-beacons-only=false` to include data frames.
- `-tx <MAC>`: tracks a specific transmitter inside the BSS (for example, a phone or laptop across the room).
- `-log captures.jsonl`: appends detection snapshots in JSONL format.

Pressing `Ctrl+C` automatically restores the interface to its previous mode. To hand control back to NetworkManager:

```sh
sudo nmcli device set wlan0 managed yes
```

# 🤝 Contributors

<a href="https://github.com/BGLuis/scanner-wifi/graphs/contributors">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/contributors/BGLuis/scanner-wifi.svg?title=false&preset=transparent&border=false&mode=dark" /><img alt="Contributors" src="https://shieldcn.dev/contributors/BGLuis/scanner-wifi.svg?title=false&preset=transparent&border=false&mode=light" /></picture>
</a>

# 📄 License

Distributed under the [MIT](LICENSE) license.
