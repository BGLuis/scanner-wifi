<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/header/graph.svg?title=Scanner+Wi-Fi&subtitle=Detec%C3%A7%C3%A3o+de+presen%C3%A7a+e+movimento+por+Wi-Fi+em+Go+puro&logo=go&align=left&mode=dark" /><img alt="Scanner Wi-Fi" src="https://shieldcn.dev/header/graph.svg?title=Scanner+Wi-Fi&subtitle=Detec%C3%A7%C3%A3o+de+presen%C3%A7a+e+movimento+por+Wi-Fi+em+Go+puro&logo=go&align=left&mode=light" /></picture>
</p>

<p align="center"><b>Português (BR)</b> · <a href="README.en.md">English</a></p>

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

# 📖 Sobre

`scanner-wifi` é uma CLI em **Go puro** (apenas biblioteca padrão, sem `cgo`, `libpcap` ou `iw`) para detecção passiva de **presença** e **movimento** usando uma placa Wi-Fi Linux em modo monitor, sem câmeras e sem patch de firmware.

Ele se comunica diretamente com `nl80211` (via Netlink genérico) e captura quadros via `AF_PACKET`/`SOCK_RAW`:

- **Parser Radiotap** com alinhamento natural e extração de sinal por cadeia RF (`ChainSignals`).
- **Parser IEEE 802.11** (com suporte a `Order=1` / HT Control e `NDPA`) e decodificador **BFI** (*Compressed Beamforming Feedback*) para **VHT (802.11ac)** e **HE (802.11ax)**.
- **Detector de 3 estados** (`IDLE`, `PRESENCE` e `MOTION`) com reamostragem em buckets de `100 ms`, filtro Hampel (`window=5`), janela deslizante padrão de `1s` (`PresenceWindow=500ms`), diferencial entre cadeias RF (`c0 - c1`) para atenuar saltos de AGC, fusão paralela `bfi+rssi`, histerese anti-*chattering* e saída imediata em mudanças de estado.
- **Privacidade:** `probe` exibe apenas contadores agregados e BSSIDs de beacons; `sense` filtra pelo `-bssid` alvo e não grava payloads.

> Análise técnica completa, benchmarks reais em RF e limitações: [docs/reports/WIFI-SENSING-RADAR.md](docs/reports/WIFI-SENSING-RADAR.md).

# 📋 Motivo

Experimentar detecção de presença e movimento sem câmera usando Go e nl80211/Radiotap.

# 💻 Como iniciar

### Requisitos

- [Go](https://go.dev/dl/) 1.27.5
- [Linux](https://www.kernel.org/) com interface Wi-Fi compatível com modo monitor (`nl80211`)

### Instalação

1. Clone o repositório:

   ```sh
   git clone https://github.com/BGLuis/scanner-wifi.git
   ```

2. Entre no diretório do projeto:

   ```sh
   cd scanner-wifi
   ```

3. Execute os testes e compile o binário:

   ```sh
   go test -v -race ./...
   go vet ./...
   go build -o bin/scanner-wifi ./cmd/scanner-wifi
   ```

### Uso

#### 1. Inspecionar a placa (sem `sudo` e sem `iw`)

```sh
./bin/scanner-wifi info -iface wlan0
```

#### 2. Sondar se o roteador/clientes emitem quadros BFI (requer `sudo`)

Caso o NetworkManager interfira na troca para modo monitor, libere a interface antes (ela precisa estar livre; não derrube a conexão que você usa):

```sh
sudo nmcli device set wlan0 managed no
sudo ./bin/scanner-wifi probe -iface wlan0 -channel 48 -width 80 -bssid <BSSID_DO_ROTEADOR> -duration 30s
```

#### 3. Detecção de presença e movimento em tempo real

```sh
sudo ./bin/scanner-wifi sense -iface wlan0 -channel 48 -width 80 -bssid <BSSID_DO_ROTEADOR> -delay 10s -calibrate 10s -window 1s -interval 500ms -k 3.5 -mode auto
```

Principais flags do `sense`:

- `-delay 10s`: contagem regressiva (com aviso sonoro `\a`) para sair da sala antes da calibração.
- `-beacons-only`: restringe o RSSI a beacons do AP (~10 Hz, potência TX fixa, sem saltos de beamforming de rajadas de dados). Ativado por **padrão** quando `-tx` é o próprio `-bssid`; use `-beacons-only=false` se quiser incluir quadros de dados.
- `-tx <MAC>`: monitora o enlace de outro transmissor específico dentro do BSS (ex.: celular ou notebook do outro lado do cômodo).
- `-log captures.jsonl`: grava os snapshots de detecção em formato JSONL.

Ao pressionar `Ctrl+C`, a interface é restaurada automaticamente ao modo anterior. Para devolver o controle ao NetworkManager:

```sh
sudo nmcli device set wlan0 managed yes
```

# 🤝 Contribuidores

<a href="https://github.com/BGLuis/scanner-wifi/graphs/contributors">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/contributors/BGLuis/scanner-wifi.svg?title=false&preset=transparent&border=false&mode=dark" /><img alt="Contribuidores" src="https://shieldcn.dev/contributors/BGLuis/scanner-wifi.svg?title=false&preset=transparent&border=false&mode=light" /></picture>
</a>

# 📄 Licença

Distribuído sob a licença [MIT](LICENSE).
