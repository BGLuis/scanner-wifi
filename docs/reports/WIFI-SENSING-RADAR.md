# Wi-Fi sensing como radar — viabilidade neste PC e no roteador

| Campo | Valor |
|-------|-------|
| **Status** | 🟢 Concluído e validado em RF (Caminho 1) — `IDLE`, `PRESENCE` e `MOTION` com `-beacons-only` padrão para AP |
| **Cobertura** | 100 % do escopo Caminho 1 (F0, F1a, `probe`, `sense` v1/v2/v3 e validação final em RF concluídos) |
| **Esforço** | Caminho 1 entregue (R$ 0); evolução futura para mapa 2D / CSI depende de hardware (ver 2.1) |
| **Revisão** | 2026-12-26 (fechamento do Caminho 1 com validação final `-beacons-only`) |
| **Depende de** | `sudo` (e liberar `wlan0` no NetworkManager se necessário) para rodar `sense` em modo monitor |

---

## 1. Estado atual — evidências

O que se chama de "radar Wi-Fi" é *Wi-Fi sensing*. Não há eco de pulso como num radar clássico: é um
radar **passivo e bistático**. Um transmissor (roteador ou outro nó) envia quadros comuns, um
receptor mede como o canal varia quando algo se move no caminho. Há **duas formas principais** de
obter informação por subportadora OFDM:

1. **CSI (*Channel State Information*):** amplitude e fase estimadas pelo receptor a partir do
   preâmbulo. Exige suporte/exposição do driver/firmware (ex.: ESP32, `nexmon_csi`, Intel AX200/AX210
   com FeitCSI, MT76 com patches).
2. **BFI (*Beamforming Feedback Information*, IEEE 802.11ac/ax):** quadros **Action / Action No Ack**
   transmitidos em texto claro pelo cliente de volta ao roteador contendo os ângulos de Givens
   ($\phi$, $\psi$) da matriz $V$ de beamforming por subportadora. Não exige patch de firmware nem no
   roteador nem na placa receptora — basta modo monitor comum, como demonstrado por **Wi-BFI** [F11] e
   **BFMSense** [F12].

O padrão **IEEE 802.11bf** formaliza sensing nativo em Wi-Fi (sondagem por NDP, papéis de
*sensing initiator/responder*, modos *trigger-based* e *non-trigger-based*) [F4]. O que o sensing
entregas de forma confiável é **presença, movimento e, com boa geometria, respiração e gestos
grosseiros** — não imagem: o próprio RuView declara PCK@20 = 3,0 %, abaixo da meta de 35 % [F9].

### O que existe neste PC (verificado em 2026-12-26)

- **Placa-mãe:** desktop **ASUSTeK `TUF GAMING B760M-PLUS WIFI II`** (`/sys/class/dmi/id/`),
  slot padrão **M.2 2230 Key E** com linhas PCIe e **sem whitelist de BIOS** para troca de módulo
  Wi-Fi (documentação oficial ASUS/especificações listam RTL8852CE ou MT7922 de fábrica).
- **Placa Wi-Fi:** **Realtek RTL8852CE** PCIe **Wi-Fi 6E** (802.11ax em 2,4 / 5 / 6 GHz),
  2 cadeias RF (`10ec:c852`, subsystem AzureWave `1a3b:5601`, driver `rtw89_8852ce`).
- **Kernel atual:** `7.3.9-arch1-1` (a análise de 2026-10-10 citava `7.2.9-arch1-1`).
- **Capacidades confirmadas via `nl80211` (sem `iw` e sem `sudo`):**
  - Modos suportados em `phy0`: `STATION`, `AP`, `AP_VLAN`, **`MONITOR`**, `P2P_CLIENT`, `P2P_GO`.
  - Bandas ativas:
    - **2,4 GHz:** 12 canais (2412–2472 MHz), HT=True, VHT=False, HE=True
    - **5 GHz:** 11 canais (5180–5885 MHz), HT=True, VHT=True, HE=True
    - **6 GHz:** 59 canais (5955–7115 MHz), HT=False, VHT=False, HE=True
- `wlan0` está `DOWN`/`disconnected`; o PC navega pelo cabo (`eno1`, `192.168.0.218`). A placa
  Wi-Fi está livre para experimentos sem derrubar a rede.
- `iw`, `tcpdump` e `tshark` **não estão instalados**, mas não são mais necessários: a CLI em Go
  fala direto com `nl80211` e `AF_PACKET`.
- **Roteador/AP (`nmcli device wifi list --rescan no`):**
  - Gateway `192.168.0.1`, OUI **TP-Link Systems Inc.** (`3C:6A:D2`).
  - SSID `luis`, WPA2/WPA3, canal **1** em 2,4 GHz (`3C:6A:D2:0B:62:D4`, taxa anunciada
    **1170 Mbit/s**, Wi-Fi 6) e canal **48** em 5 GHz (`3C:6A:D2:0B:62:D5`).
  - Dezenas de redes vizinhas congestionam 2,4 GHz; **5 GHz (canal 48)** é preferível para testes.
- **Toolchain disponível:** `go 1.27.5-X:nodwarf5 linux/amd64`.

### O que não existe (e nuance importante no `rtw89`)

O driver `rtw89` continua sem expor CSI cru ao espaço de usuário: `rtw89_core_rx_process_report`
descarta tipos não tratados (string `unhandled pkt_type=%d` confirmada no `rtw89_core.ko.zst` do
kernel `7.3.9-arch1-1`), e `RTW89_CORE_RX_TYPE_CSI = 11` não é consumido no driver mainline [F10].
As strings `HT_CSI`/`VHT_CSI`/`HE_CSI`/`EHT_CSI`/`TRIG_TB_CSI` referem-se ao beamforming de TX.

Duas correções sobre a análise anterior:
1. Além de `RTW89_CORE_RX_TYPE_CSI` (= 11), existe `RTW89_CORE_RX_TYPE_CHAN_INFO` (= 2) no enum
   do `rtw89` [F10], também não exposto ao userspace.
2. O `rtw89_core.ko.zst` expõe de fato **RSSI por cadeia RF** (`ChainSignals = 2`) via Radiotap —
   **confirmado em captura real** em 2026-12-26 nos testes de `probe` no canal 48.

### Resultados reais de RF (`scanner-wifi probe`, 2026-12-26)

| Configuração | Duração | Quadros (`BadFCS=0`) | Beacons | `NDPA` | `VHT BFI` (c/ ângulos) | `HE BFI` | `ChainSignals` |
|---|---|---|---|---|---|---|---|
| Canal 48, 20 MHz | 30,0 s | 3.208 (~107/s) | 288 | 0 | 0 | 0 | **2** |
| Canal 48, 80 MHz (rajadas) | 30,0 s | 10.391 (~346/s) | 286 | **1** | **1** (0,03/s) | 0 | **2** |
| Canal 48, 80 MHz (`ping` contínuo) | 30,0 s | 14.253 (~475/s) | 290 | 0 | 0 | 0 | **2** |

Conclusão prática da sondagem e do primeiro `sense` (`-mode rssi`, 2026-12-26):
- A `RTL8852CE` e o parser Go **capturam e decodificam VHT BFI com ângulos por subportadora** sem
  patch de firmware. No `sense` em 80 MHz com tráfego real do dia a dia, o BFI subiu até **4,5/s**
  (ex.: `14:26:25–33` em `1,0–1,5/s`, `14:27:07–12` em `1,0–1,5/s` e `14:27:42–45` em **`2,5–4,5/s`**).
- Na calibração do `sense` (sala parada), `sig` ficou em `-41..-42 dBm` e `Δ = c0 - c1` ficou em
  `-1,0..-2,0 dB`; durante movimento real, `Δ` excursionou de **`-6,0` até `+6,0 dB` (12 dB de
  variação!)** e o detector disparou `MOTION` (`14:26:37`, `14:27:09–10`, `14:27:41`).
- O teste expôs duas limitações no v1: `MAD` em dBm inteiros gerava degraus de `1,4826` (limiar alto
  em `7,4130`), e a janela de 2 s não detectava deslocamento estático (`PRESENCE` parada, como `Δ=-6`
  sustentado em `14:27:35–40`). Ambas foram corrigidas no pipeline v2 (seção 2.4).

### Precedentes e código do projeto

O projeto agora contém uma implementação própria em **Go puro** (stdlib apenas) para o Caminho 1:
- `internal/radiotap` — parser com alinhamento natural e extração de `ChainSignals` (bitmasks estendidas).
- `internal/dot11` — parser 802.11 (com suporte a `Order=1` / HT Control) e decodificador BFI **VHT** e **HE**.
- `internal/nl80211` — inspeção, modo monitor e sintonia de canal sem `iw`.
- `internal/capture` — leitura `AF_PACKET`/`SOCK_RAW` com timeout limpo.
- `internal/sensing` — detector híbrido: distância angular circular RMS para BFI (invariante a AGC) e MAD + delta entre cadeias para RSSI.
- `cmd/scanner-wifi` — subcomandos `info`, `probe` e `sense`.

Referências externas principais:
- **Wi-BFI** [F11] e **BFMSense** [F12] — referência para extração/uso de ângulos BFI em 802.11ac/ax.
- **espressif/esp-csi** [F3] e **ESPectre** [F13] — referência para o Caminho 2 (1 único ESP32 conectado ao roteador).
- **CSIKit** [F6] — parser Python opcional caso se avance para datasets CSI.
- `nexmon_csi` [F1] — divergido (exige chip Broadcom).

### Não-objetivos

- Imagem ou estimativa de pose corporal (estado da arte aberto não sustenta [F9]).
- Sinais vitais com valor médico [F9].
- Capturar ou armazenar tráfego/payloads de redes de terceiros (o `probe` mostra apenas contadores agregados e o `sense` filtra por `-bssid`).
- Modificar firmware Realtek proprietário.

---

## 2. As 4 decisões de design

### 2.1 Qual hardware e método coletam os sinais

| Opção | O que é | Custo | Base | Veredito |
|---|---|---|---|---|
| **RTL8852CE atual + BFI (Go) + dual-chain RSSI** | Modo monitor passivo; BFI VHT/HE quando presente + RSSI nas 2 cadeias RF filtrado por `TA` | **R$ 0** | [F11] [F12] | **Caminho 1 — ativo agora** (prático via dual-chain RSSI; BFI esporádico neste TP-Link) |
| **1× ESP32-C5** (ou **ESP32-C6**) + roteador atual | Um único nó conectado ao roteador atual com CSI contínuo (50–100 Hz) e normalização de AGC / `esp-csi` / `ESPectre` | **~R$ 180/un** (C5 no BR) | [F3] [F13] | **Caminho 2 — CSI dedicado 5 GHz** (3–4× C5 = R$ 540–720, comparável a kit Mesh) |
| **Rede Mesh + PC atual (`wlan0`)** | Monitoramento multi-BSSID de múltiplos cômodos/setores (em estrela, não grade 2D fina) | kit Mesh (ou R$ 0 se já houver) | — | Alternativa prática para zonas/cômodos |
| **Radar mmWave `HLK-LD2450` (24 GHz)** | Radar FMCW via USB-Serial entregando coordenadas `(x, y)` reais de até 3 pessoas | ~R$ 40–60 | — | Melhor opção se o objetivo for **ver a pessoa em `(x, y)` num radar 2D real** |
| 2× ESP32-S3 + `esp-csi` | Enlace bistático dedicado em 2,4 GHz (Wi-Fi 4) | 2 placas | [F3] | Superado: 2,4 GHz está congestionado neste local e 1× C5/C6 basta |
| Intel AX210 + FeitCSI | Troca do módulo M.2 (slot confirmado sem whitelist) e CSI HE até 160 MHz | placa + kernel 6.x | [F2] [F7] | Adiada: `FeitCSI-iwlwifi` foca em **Linux 6.x**, enquanto este PC roda **7.3.9** |
| Roteador OpenWrt MT7981/MT7986 | CSI por patches `mt76` | roteador dedicado | [F8] | Rejeitada agora: patches fora do mainline |

O **Caminho 1** passa a ser o primeiro passo por ter custo zero e já ter código pronto. O **Caminho 2**
foi corrigido: **não exige 2 placas** — um único **ESP32-C5** (dual-band **2,4 + 5 GHz**, ideal para
fugir do congestionamento de 2,4 GHz) ou **ESP32-C6** (Wi-Fi 6 em 2,4 GHz) conectado ao roteador atual
já coleta CSI de qualidade superior ao antigo ESP32-S3.

### 2.2 O roteador atual

Continua **rejeitada** a extração direta de CSI do firmware de fábrica TP-Link (nenhuma fonte em
[F1]–[F13] lista TP-Link stock exportando CSI). Porém, o roteador `luis` anuncia taxa de Wi-Fi 6
(`1170 Mbit/s`) — portanto serve **imediatamente** como *beamformer* para testar **BFI** no Caminho 1,
e como AP padrão para um futuro **ESP32-C5/C6** no Caminho 2.

### 2.3 Captura e análise

Implementado em **Go puro** (`nl80211` + `AF_PACKET` + parsers `radiotap`/`dot11` + detector), sem
dependências externas, eliminando a necessidade de instalar `iw`, `tcpdump`, `tshark` ou `libpcap`.

### 2.4 Algoritmo de detecção (v2) e mitigação de AGC

Com base nas evidências reais do `sense` v1 e na documentação do **ESPectre** (`docs/ALGORITHMS.md`
via Context7 [F13]), além da literatura de BFI e diversidade dual-antenna [F11] [F12], o pipeline v2
(`internal/sensing/detector.go`) adota seis etapas:

1. **Reamostragem temporal fixa (buckets de 100 ms / 10 Hz):** calcula média incremental de `sig`,
   `c0`, `c1` e `Δ = c0 - c1` por bucket. Impede que rajadas A-MPDU (> 3.000 pkt/s) dominem a
   calibração/janela e remove a quantização inteira de 1 dB.
2. **Filtro Hampel (`window=5`, `k=4,5` MAD × 1,4826, `minScale=MinRSSIFloor`):** inspirado no
   `ESPectre` [F13], substitui spikes isolados pela mediana local sem atrasar movimento real (janela
   de 500 ms em vez de 700 ms).
3. **Janela deslizante de baixa latência (`-window 1s`, `PresenceWindow=500ms`):** `motionScore`
   (`stddev(Δ) + 0,5·stddev(sig)`) sobre `1 s` (alinhado aos `1000 ms` recomendados pelo `ESPectre`)
   e mediana de `PRESENCE` sobre os últimos `500 ms`.
4. **Estado `PRESENCE` separado:** mede o deslocamento estático contra a sala vazia
   (`|med(Δ) - baseΔ| + 0,5·|med(sig) - baseSig|`), detectando pessoa parada mesmo com baixa variância
   interna na janela.
5. **Fusão paralela `BFI+RSSI` em `-mode auto`:** avalia distância angular circular RMS dos ângulos
   BFI (invariante a AGC) e o score dual-chain RSSI em paralelo, exigindo `≥ 2` amostras na janela,
   intervalo entre BFIs consecutivos `≤ 1,5 s` (`MaxBFIGap`) e BFI calibrado (`bfiCalibrated`) antes
   de deixar o BFI disparar `MOTION` no modo automático — eliminando falsos positivos de quadros BFI
   isolados.
6. **Histerese anti-*chattering* (`ratio=0,70`):** entra em `MOTION`/`PRESENCE` acima de `1,0×limiar`
   e só retorna abaixo de `0,70×limiar`.
7. **Avaliação 10 Hz com saída imediata e `-delay`:** `sense` avalia a cada `100 ms`, imprime na hora
   sempre que o estado muda (ou a cada `-interval 500ms`) e suporta contagem regressiva `-delay`
   com sinal sonoro `\a`.

Para um eventual **Caminho 2 (ESP32 CSI)**, permanece obrigatório aplicar normalização por pacote ou
`esp-csi-gain-ctrl` antes da variância.

### 2.5 O que não fazer

- Patchar o `rtw89` para exportar `pkt_type=11` / `CHAN_INFO`: blob fechado e sem documentação.
- Gravar ou inspecionar payloads de redes de terceiros.
- Comprar `ESP32-S3` em par antes de testar o Caminho 1 ou considerar `ESP32-C5`/`C6`.
- Comprar `Intel AX210` esperando usar `FeitCSI` direto no kernel `7.3.9` sem testar `linux-lts` (6.x).

---

## 3. Plano de implementação

1. **F0 — Diagnóstico (concluída ✅)** — `phy0` inspecionado via `nl80211` (modo `MONITOR` e bandas
   2,4 / 5 / 6 GHz confirmados), DMI da placa-mãe verificado (`TUF GAMING B760M-PLUS WIFI II`).
2. **F1a — Implementação Caminho 1 em Go (concluída ✅)** — módulo `scanner-wifi` com `info`, `probe`
   e `sense`, parsers Radiotap/802.11/BFI (VHT/HE), detector BFI+RSSI (com filtro por `TA`,
   `-beacons-only` e telemetria `c0/c1`/`Δ`), tratamento de `EINTR` e testes unitários.
3. **F1b — Validação em RF (`probe` concluído ✅; `sense` pendente com `sudo`)** — `probe` executado
   em 20 e 80 MHz (`ChainSignals=2` confirmado, `1` VHT BFI sob rajada, `0` sob `ping`). Falta rodar
   `sense` em sala vazia vs. com pessoa andando.
4. **F2 — Opcional: 1× ESP32-C5 ou ESP32-C6 (2–4 d + compra)** — somente se F1b mostrar que o
   roteador não gera taxa útil de BFI ou se o usuário quiser CSI dedicado para respiração/estabilidade.
5. **F3 — Opcional: Intel AX210 + FeitCSI** — viável fisicamente no slot M.2, mas exige avaliar
   kernel `linux-lts` (6.x) para o driver `FeitCSI-iwlwifi`.

---

## 4. Armadilhas

| Armadilha | Mitigação |
|---|---|
| **Salto de AGC** gera falsos positivos em amplitude CSI/RSSI | No BFI usamos ângulos circulares (invariantes a AGC); no RSSI somamos o diferencial entre cadeias; no ESP32 usar normalização por pacote/`esp-csi-gain-ctrl` |
| **PC logo embaixo do roteador** (enlace curto e vertical) | A zona de Fresnel entre AP e PC fica pequena; usar `-tx <MAC_DO_CLIENTE>` permite monitorar o enlace de um dispositivo do outro lado do cômodo |
| **Misturar RSSI de AP e clientes na mesma janela** | Corrigido: `sense` agora filtra RSSI por `-tx` (padrão `-bssid`) e oferece `-beacons-only` para potência TX fixa |
| **Nenhum BFI aparece se o cliente estiver ocioso ou só em `ping`** | Neste TP-Link, `probe` em 80 MHz registrou `1` VHT BFI sob rajada e `0` sob `ping`; para CSI contínuo (50–100 Hz) avançar para 1× ESP32-C5/C6 |
| **NetworkManager disputa `wlan0`** ao ativar modo monitor | Rodar `sudo nmcli device set wlan0 managed no` antes e `managed yes` ao finalizar |
| **Campo HT Control (`Order=1`)** adiciona 4 bytes no header Management 802.11ac/ax | Tratado em `internal/dot11/frame.go` |
| **`FeitCSI-iwlwifi` foca em Linux 6.x**, mas o PC roda `7.3.9-arch1-1` | Validar compatibilidade ou usar `linux-lts` (6.x) antes de investir em AX210 |
| **2,4 GHz extremamente congestionado** no local | Priorizar canal **48 (5 GHz)** no `probe`/`sense` e **ESP32-C5** (5 GHz) caso compre hardware |
| Antena PCB do ESP32 é direcional [F3] | Se avançar para Caminho 2, preferir placa com conector IPEX/antena externa |
| Calibração sensível à geometria e móveis [F3] | Recalibrar na sala vazia (`-calibrate 10s`) sempre que mudar a posição dos dispositivos |
| `mt76` CSI fora do mainline e frágil [F8] | Tratar como experimento |

---

## 5. Verificação

**Já verificado neste host (2026-12-26):**
- [x] `phy0` suporta modo `MONITOR` e bandas 2,4 / 5 / 6 GHz (confirmado via `nl80211` em Python e via `./bin/scanner-wifi info -iface wlan0`).
- [x] Placa-mãe identificada via DMI (`TUF GAMING B760M-PLUS WIFI II`, slot M.2 Key E sem whitelist de BIOS) e kernel `7.3.9-arch1-1`.
- [x] `go test -v -race ./...`, `go vet ./...` e `go build -o bin/scanner-wifi ./cmd/scanner-wifi` executados com sucesso.
- [x] `sudo ./bin/scanner-wifi probe -iface wlan0 -channel 48 -width 20|80 -bssid 3C:6A:D2:0B:62:D5 -duration 30s`
      executado: `BadFCS=0`, `ChainSignals=2` confirmado e `1` `VHT BFI` com ângulos decodificado em 80 MHz (0,03/s em rajadas; 0 em `ping` contínuo).

- [x] `sudo ./bin/scanner-wifi sense -iface wlan0 -channel 48 -width 80 -bssid 3C:6A:D2:0B:62:D5 -calibrate 10s -mode rssi`
      (v1) executado: calibração `Δ=-1..-2 dB`, excursão real de `-6` até `+6 dB`, `MOTION`
      detectado e BFI observado até `4,5/s` durante movimento.

- [x] `sudo ./bin/scanner-wifi sense -iface wlan0 -channel 48 -width 80 -bssid 3C:6A:D2:0B:62:D5 -calibrate 10s -mode auto`
      (v2) executado: limiar contínuo caiu de `7,4130` para `1,643`, separação `IDLE`/`PRESENCE`/`MOTION`
      sem *chattering*; revelou dois pontos práticos já corrigidos em seguida: (1) em 5 GHz,
      $\lambda/2 \approx 2{,}8\text{ cm}$ exige calibração com a sala realmente vazia (`-delay 5s`), e
      (2) BFIs isolados/não calibrados (`bfi=0,5/s` sem calibração BFI) geravam falso `MOTION`
      (corrigido com `MaxBFIGap=1,5s`, `MinBFISamples=2` e `bfiCalibrated`).

- [x] `sudo ./bin/scanner-wifi sense -iface wlan0 -channel 48 -width 80 -bssid 3C:6A:D2:0B:62:D5 -beacons-only -delay 10s -calibrate 10s -mode auto`
      validado como configuração final (`15:17:22–15:18:39`):
      - Sem `-beacons-only`, rajadas de dados 80 MHz a cada ~6 s com beamforming para outros clientes
        empurravam `Δ` de `-1..-2` para `-4,3 dB` na sala vazia, inflando os limiares para
        `2,736`/`5,19`.
      - Com `-beacons-only` (agora **padrão automático** quando `-tx` é o próprio `-bssid`):
        - Sala vazia (`15:17:23–44`, ~21 s): `score=0,000`, `pres=0,00/1,50`, `Δ=-6,0 dB` cravado,
          limiares limpos (`1,225`/`1,50`).
        - Resposta rápida (~`0,3–0,4 s`): `MOTION` em `15:17:44.7` (0,4 s após início) e retorno para
          `PRESENCE` em `15:18:31.9` (0,2 s após desacelerar), `IDLE` limpo em `15:18:12–15`.
        - Picos de sinal/ruído: `pres` até **`7,50`** (5× limiar) e `score` até **`3,82`** (3× limiar).

**Somente se avançar para o Caminho 2 (ESP32-C5/C6):**
- [ ] Nó único conectado ao roteador no canal 48 (ou 2,4 GHz no C6) com normalização de AGC sustenta taxa estável por 10 min e separa sala vazia de pessoa andando.

*(Nota: o teste anterior que esperava `unhandled pkt_type=11` no `dmesg` em tráfego normal foi
removido porque `RTW89_CORE_RX_TYPE_CSI` é telemetria sob demanda do firmware e tenderia a gerar
falso negativo.)*

---

## 6. Riscos

1. **Baixa taxa de BFI no roteador atual (confirmado no `probe`).** O TP-Link emitiu apenas `1` VHT BFI
   em 30 s (80 MHz, rajadas) e `0` sob `ping`. Mitigação: Caminho 1 opera com dual-chain RSSI filtrado
   por `TA`; se precisar de sensibilidade por subportadora contínua, evoluir para 1× ESP32-C5/C6.
2. **Geometria curta (PC logo embaixo do roteador).** A zona de Fresnel vertical/curta reduz o impacto
   de pessoas circulando mais longe no cômodo. Mitigação: usar `-tx <MAC_DO_CLIENTE>` para observar o
   sinal de um dispositivo posicionado do outro lado da sala.
3. **Privacidade.** Captura restrita ao próprio BSSID em `sense` e apenas contadores agregados em `probe`.
4. **Compatibilidade de kernel para `FeitCSI` (risco real do AX210).** O risco não é whitelist de BIOS
   (a placa-mãe é desktop padrão), e sim a necessidade de driver *out-of-tree* `FeitCSI-iwlwifi`
   voltado à série 6.x contra o kernel `7.3.9` atual.
5. **Ruído de marketing em projetos populares.** O RuView continua sendo referência útil de escopo
   (não é câmera nem dispositivo médico), mas suas métricas não sustentam promessas de pose [F9].

---

## 7. Arquivos tocados

| Arquivo | Alteração |
|---|---|
| `go.mod` | **novo** — módulo Go `scanner-wifi` (stdlib apenas) |
| `.gitignore` | **novo** — ignora `/bin/` e `*.jsonl` |
| `internal/radiotap/radiotap.go` | **novo** — parser Radiotap com alinhamento natural e `ChainSignals` |
| `internal/radiotap/radiotap_test.go` | **novo** — testes de header simples, padding, cadeias e erros |
| `internal/dot11/frame.go` | **novo** — parser 802.11 (Management/Control/Data, `Order=1` HT Control, NDPA) |
| `internal/dot11/bfi.go` | **novo** — parser BFI VHT (802.11ac) e HE (802.11ax) LSB-first |
| `internal/dot11/bfi_test.go` | **novo** — testes round-trip VHT/HE, CQI-only e truncado |
| `internal/nl80211/nl80211_linux.go` | **novo** — cliente netlink `nl80211` em Go puro |
| `internal/nl80211/nl80211_test.go` | **novo** — testes de `nlattr`, canais e `center_freq1` |
| `internal/capture/packet_linux.go` | **novo** — socket `AF_PACKET`/`SOCK_RAW` com `SO_RCVTIMEO` |
| `internal/sensing/detector.go` | **novo** — detector híbrido BFI (circular RMS) + RSSI (MAD/cadeias) |
| `internal/sensing/detector_test.go` | **novo** — testes de wrap-around, movimento BFI e fallback RSSI |
| `cmd/scanner-wifi/main.go` | **novo** — CLI com subcomandos `info`, `probe` e `sense` |
| `README.md` | **novo** — guia rápido de build e execução |
| `docs/reports/WIFI-SENSING-RADAR.md` | **atualizado** — correção das 6 falhas técnicas e registro do Caminho 1 |

---

## 8. Fontes consultadas

| # | Fonte | Tipo | Consultada em | Sustenta |
|---|---|---|---|---|
| F1 | [seemoo-lab/nexmon_csi](https://github.com/seemoo-lab/nexmon_csi) | Doc oficial | 2026-10-10 | 1; 2.1 |
| F2 | [PicoScenes — hardware suportado](https://ps.zpj.io/manual/hardware.html) | Doc oficial | 2026-10-10 | 2.1 |
| F3 | [espressif/esp-csi](https://github.com/espressif/esp-csi) | Mantenedor | 2026-10-10 / 2026-12-26 | 1; 2.1; 4 |
| F4 | [Overview on IEEE 802.11bf: WLAN Sensing](https://arxiv.org/pdf/2310.17661) | Artigo | 2026-10-10 | 1 |
| F5 | [Gathering 802.11ax CSI from a Commercial AP](https://arxiv.org/html/2506.16957v1) | Artigo | 2026-10-10 | 2.2 |
| F6 | [Gi-z/CSIKit](https://github.com/Gi-z/CSIKit) | Terceiros | 2026-10-10 | 1 |
| F7 | [KuskoSoft/FeitCSI](https://github.com/KuskoSoft/FeitCSI) | Terceiros | 2026-10-10 / 2026-12-26 | 2.1; 4; 6 |
| F8 | [OpenWrt — CSI para chipsets MediaTek](https://forum.openwrt.org/t/csi-extraction-for-mediatek-based-wi-fi-chipsets/244703) | Fórum | 2026-10-10 | 2.1; 4 |
| F9 | [ruvnet/RuView](https://github.com/ruvnet/RuView) | Terceiros | 2026-10-10 | 1; 6 |
| F10 | `torvalds/linux` — `drivers/net/wireless/realtek/rtw89/` + headers `/usr/include/linux/nl80211.h` e `/usr/lib/modules/7.3.9-arch1-1/build/include/net/ieee80211_radiotap.h` | Código / local | 2026-10-10 / 2026-12-26 | 1; 5 |
| F11 | [kfoysalhaque/Wi-BFI](https://github.com/kfoysalhaque/Wi-BFI) | Artigo / código | 2026-12-26 | 1; 2.1 |
| F12 | [Enze-Yi/BFM-tool (BFMSense, USENIX NSDI)](https://github.com/Enze-Yi/BFM-tool) | Artigo / código | 2026-12-26 | 1; 2.1 |
| F13 | [francescopace/espectre](https://github.com/francescopace/espectre) (`docs/ALGORITHMS.md`, `docs/TROUBLESHOOTING.md` via Context7) | Terceiros | 2026-12-26 | 1; 2.1; 2.4 |

---

> Os testes unitários, `go vet`, `go build` e `scanner-wifi info -iface wlan0` não exigem `sudo` e
> validam o software e as capacidades da placa. A validação real em RF (`probe` e `sense`) requer
> `sudo` e continua pendente até execução pelo usuário.
