package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"scanner-wifi/internal/capture"
	"scanner-wifi/internal/dot11"
	"scanner-wifi/internal/nl80211"
	"scanner-wifi/internal/radiotap"
	"scanner-wifi/internal/sensing"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "info":
		err = runInfo(os.Args[2:])
	case "probe":
		err = runProbe(os.Args[2:])
	case "sense":
		err = runSense(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "subcomando desconhecido: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "erro: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`scanner-wifi — Wi-Fi sensing passivo (BFI 802.11ac/ax + fallback RSSI)

Uso:
  scanner-wifi info  [flags]   Inspeciona capacidades da placa via nl80211 (sem iw/sudo)
  scanner-wifi probe [flags]   Verifica se o roteador/clientes emitem quadros BFI/NDPA
  scanner-wifi sense [flags]   Calibra sala vazia e detecta movimento em tempo real

Use "scanner-wifi <subcomando> -h" para ver as flags de cada comando.`)
}

func runInfo(args []string) error {
	fs := flag.NewFlagSet("info", flag.ContinueOnError)
	iface := fs.String("iface", "wlan0", "interface Wi-Fi")
	if err := fs.Parse(args); err != nil {
		return err
	}

	info, err := nl80211.Inspect(*iface)
	if err != nil {
		return err
	}

	fmt.Printf("Interface: %s (ifindex=%d)\n", info.Interface, info.Ifindex)
	fmt.Printf("PHY:       %s (wiphy=%d)\n", info.WiphyName, info.Wiphy)
	fmt.Printf("Modo atual: %s\n", info.IfTypeName)
	if info.CurrentFreqMHz > 0 {
		fmt.Printf("Frequência atual: %d MHz\n", info.CurrentFreqMHz)
	}
	fmt.Printf("Modos suportados: %s\n", strings.Join(info.SupportedModes, ", "))
	fmt.Printf("Suporta MONITOR: %v\n", info.SupportsMonitor())
	fmt.Println("Bandas:")
	for _, b := range info.Bands {
		fmt.Printf("  - %-6s: %2d canais ativos (%d-%d MHz) | HT=%v VHT=%v HE=%v\n",
			b.Name, b.ActiveFreqs, b.MinFreqMHz, b.MaxFreqMHz, b.HT, b.VHT, b.HE)
	}
	return nil
}

func prepareInterface(iface string, autoMonitor bool, channel, width, centerFreq int) (func(), error) {
	cleanup := func() {}
	if autoMonitor {
		prevType, err := nl80211.SetMonitorMode(iface)
		if err != nil {
			return cleanup, fmt.Errorf("falha ao ativar modo monitor em %s (tente com sudo e verifique se o NetworkManager não está gerenciando a interface): %w", iface, err)
		}
		cleanup = func() {
			if prevType != nl80211.IftypeMonitor {
				if err := nl80211.RestoreMode(iface, prevType); err != nil {
					fmt.Fprintf(os.Stderr, "aviso: falha ao restaurar %s para modo %d: %v\n", iface, prevType, err)
				}
			}
		}
	}
	if channel > 0 {
		if err := nl80211.SetChannel(iface, channel, width, centerFreq); err != nil {
			cleanup()
			return func() {}, fmt.Errorf("falha ao sintonizar canal %d (%d MHz): %w", channel, width, err)
		}
	}
	return cleanup, nil
}

func matchesBSSID(frame dot11.Frame, target dot11.MAC) bool {
	if target.IsZero() {
		return true
	}
	return frame.BSSID == target || frame.Addr1 == target || frame.Addr2 == target
}

func runProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	iface := fs.String("iface", "wlan0", "interface Wi-Fi")
	channel := fs.Int("channel", 48, "canal Wi-Fi (0 para manter atual)")
	width := fs.Int("width", 20, "largura do canal em MHz (20, 40, 80, 160)")
	centerFreq := fs.Int("center-freq", 0, "override opcional da frequência central (MHz)")
	bssidStr := fs.String("bssid", "", "filtro opcional por BSSID")
	duration := fs.Duration("duration", 30*time.Second, "duração da sondagem")
	autoMonitor := fs.Bool("auto-monitor", true, "ativar e restaurar modo monitor automaticamente")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var targetBSSID dot11.MAC
	if *bssidStr != "" {
		var err error
		targetBSSID, err = dot11.ParseMAC(*bssidStr)
		if err != nil {
			return fmt.Errorf("BSSID inválido %q: %w", *bssidStr, err)
		}
	}

	cleanup, err := prepareInterface(*iface, *autoMonitor, *channel, *width, *centerFreq)
	if err != nil {
		return err
	}
	defer cleanup()

	src, err := capture.Open(*iface, 50*time.Millisecond)
	if err != nil {
		return fmt.Errorf("falha ao abrir captura raw em %s: %w", *iface, err)
	}
	defer func() { _ = src.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	start := time.Now()
	deadline := start.Add(*duration)
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var (
		totalFrames uint64
		badFCS      uint64
		beacons     uint64
		ndpaCount   uint64
		vhtBFI      uint64
		heBFI       uint64
		withAngles  uint64
		maxChains   int
		lastBFI     *dot11.BFIReport
		beaconSeen  = make(map[string]uint64)
	)

	fmt.Printf("Sondando %s (canal=%d, %d MHz, duração=%s, bssid=%q)...\n",
		*iface, *channel, *width, *duration, *bssidStr)

	buf := make([]byte, 8192)
	for {
		select {
		case <-ctx.Done():
			goto done
		case <-ticker.C:
			elapsed := time.Since(start).Seconds()
			bfiTotal := vhtBFI + heBFI
			fmt.Printf("[%5.1fs] frames=%d beacons=%d ndpa=%d vht_bfi=%d he_bfi=%d (com_ângulos=%d) bfi_rate=%.2f/s max_chains=%d\n",
				elapsed, totalFrames, beacons, ndpaCount, vhtBFI, heBFI, withAngles, float64(bfiTotal)/elapsed, maxChains)
			if time.Now().After(deadline) {
				goto done
			}
		default:
			if time.Now().After(deadline) {
				goto done
			}
			n, err := src.ReadPacket(buf)
			if err != nil {
				if errors.Is(err, capture.ErrTimeout) {
					continue
				}
				return err
			}
			rt, err := radiotap.Parse(buf[:n])
			if err != nil {
				continue
			}
			if rt.BadFCS() {
				badFCS++
				continue
			}
			if len(rt.ChainSignals) > maxChains {
				maxChains = len(rt.ChainSignals)
			}
			frame, err := dot11.ParseFrame(buf[rt.HeaderLen:n], rt.HasFCS())
			if err != nil {
				continue
			}
			if !matchesBSSID(frame, targetBSSID) {
				continue
			}
			totalFrames++
			if frame.IsBeacon() {
				beacons++
				if frame.HasBSSID {
					beaconSeen[frame.BSSID.String()]++
				}
			}
			if frame.IsNDPA() {
				ndpaCount++
			}
			if rep, ok, err := dot11.ParseBFI(frame); err == nil && ok {
				if rep.Standard == "VHT" {
					vhtBFI++
				} else if rep.Standard == "HE" {
					heBFI++
				}
				if len(rep.Phi) > 0 || len(rep.Psi) > 0 {
					withAngles++
				}
				lastBFI = rep
			}
		}
	}

done:
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		elapsed = 1
	}
	bfiTotal := vhtBFI + heBFI
	fmt.Println("\n=== Resumo da sondagem ===")
	fmt.Printf("Duração: %.1fs | Quadros: %d (BadFCS descartados: %d)\n", elapsed, totalFrames, badFCS)
	fmt.Printf("Beacons: %d | NDPA: %d | VHT BFI: %d | HE BFI: %d | BFI c/ ângulos: %d (%.2f/s)\n",
		beacons, ndpaCount, vhtBFI, heBFI, withAngles, float64(bfiTotal)/elapsed)
	fmt.Printf("Cadeias RF no Radiotap (ChainSignals): %d\n", maxChains)
	if lastBFI != nil {
		fmt.Printf("Último BFI: %s %dx%d | BW=%d MHz | Ng=%d | Subportadoras=%d | AvgSNR=%.1f dB\n",
			lastBFI.Standard, lastBFI.Nr, lastBFI.Nc, lastBFI.BandwidthMHz, lastBFI.Ng, lastBFI.Subcarriers,
			func() float64 {
				if len(lastBFI.AvgSNR) == 0 {
					return 0
				}
				return lastBFI.AvgSNR[0]
			}())
	}

	if len(beaconSeen) > 0 {
		type kv struct {
			k string
			v uint64
		}
		var list []kv
		for k, v := range beaconSeen {
			list = append(list, kv{k, v})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].v > list[j].v })
		limit := len(list)
		if limit > 5 {
			limit = 5
		}
		fmt.Println("Top BSSIDs em beacons:")
		for _, item := range list[:limit] {
			fmt.Printf("  - %s (%d beacons)\n", item.k, item.v)
		}
	}

	switch {
	case withAngles > 0:
		fmt.Println("Recomendação: BFI com ângulos detectado! Use `scanner-wifi sense -mode bfi` (ou `auto`).")
	case ndpaCount > 0 || bfiTotal > 0:
		fmt.Println("Recomendação: Há sinalização de beamforming, mas poucos ângulos úteis. Gere tráfego contínuo no cliente (ex.: vídeo/speedtest) ou tente `-width 80`, e use `-mode auto`.")
	default:
		fmt.Println("Recomendação: Nenhum BFI detectado nesta janela. Gere tráfego downlink/uplink em um dispositivo Wi-Fi 5/6 no canal alvo (ex.: 5 GHz) e repita o probe; se persistir, use fallback RSSI (`sense -mode rssi`).")
	}
	return nil
}

func runSense(args []string) error {
	fs := flag.NewFlagSet("sense", flag.ContinueOnError)
	iface := fs.String("iface", "wlan0", "interface Wi-Fi")
	channel := fs.Int("channel", 48, "canal Wi-Fi (0 para manter atual)")
	width := fs.Int("width", 20, "largura do canal em MHz (20, 40, 80, 160)")
	centerFreq := fs.Int("center-freq", 0, "override opcional da frequência central (MHz)")
	bssidStr := fs.String("bssid", "", "BSSID do seu roteador (recomendado para privacidade e foco)")
	txStr := fs.String("tx", "", "MAC do transmissor para RSSI (padrão: mesmo de -bssid)")
	beaconsOnly := fs.Bool("beacons-only", false, "usar apenas beacons nas amostras RSSI (padrão: true quando -tx é o próprio -bssid; false se -tx for outro cliente)")
	delay := fs.Duration("delay", 0, "espera antes da calibração (ex.: 5s para dar tempo de sair da sala)")
	calibrate := fs.Duration("calibrate", 10*time.Second, "duração da calibração em sala vazia")
	window := fs.Duration("window", 1*time.Second, "janela deslizante")
	interval := fs.Duration("interval", 500*time.Millisecond, "intervalo de impressão no terminal (mudanças de estado saem na hora)")
	k := fs.Float64("k", 3.5, "fator de sensibilidade do limiar (baseline + k*spread)")
	mode := fs.String("mode", sensing.ModeAuto, "modo: auto, bfi ou rssi")
	autoMonitor := fs.Bool("auto-monitor", true, "ativar e restaurar modo monitor automaticamente")
	logPath := fs.String("log", "", "caminho opcional para salvar snapshots em JSONL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	beaconsFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "beacons-only" {
			beaconsFlagSet = true
		}
	})
	if !beaconsFlagSet {
		*beaconsOnly = (*txStr == "" && *bssidStr != "")
	}

	if *mode != sensing.ModeAuto && *mode != sensing.ModeBFI && *mode != sensing.ModeRSSI {
		return fmt.Errorf("modo inválido %q (use: auto, bfi ou rssi)", *mode)
	}

	var targetBSSID dot11.MAC
	if *bssidStr != "" {
		var err error
		targetBSSID, err = dot11.ParseMAC(*bssidStr)
		if err != nil {
			return fmt.Errorf("BSSID inválido %q: %w", *bssidStr, err)
		}
	}

	targetTX := targetBSSID
	if *txStr != "" {
		var err error
		targetTX, err = dot11.ParseMAC(*txStr)
		if err != nil {
			return fmt.Errorf("MAC de transmissor inválido %q: %w", *txStr, err)
		}
	}

	var logFile *os.File
	if *logPath != "" {
		var err error
		logFile, err = os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		defer func() { _ = logFile.Close() }()
	}

	cleanup, err := prepareInterface(*iface, *autoMonitor, *channel, *width, *centerFreq)
	if err != nil {
		return err
	}
	defer cleanup()

	src, err := capture.Open(*iface, 50*time.Millisecond)
	if err != nil {
		return fmt.Errorf("falha ao abrir captura raw em %s: %w", *iface, err)
	}
	defer func() { _ = src.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *delay > 0 {
		remaining := int((*delay + 500*time.Millisecond) / time.Second)
		if remaining < 1 {
			remaining = 1
		}
		for s := remaining; s > 0; s-- {
			fmt.Printf("Iniciando calibração da sala vazia em %ds... (saia da sala)\n", s)
			select {
			case <-ctx.Done():
				fmt.Println("\nCancelado durante a contagem regressiva.")
				return nil
			case <-time.After(1 * time.Second):
			}
		}
		fmt.Print("\a")
	}

	det := sensing.NewDetector(sensing.Config{
		Mode:              *mode,
		CalibrateDuration: *calibrate,
		WindowDuration:    *window,
		SensitivityK:      *k,
	}, time.Now())

	if *interval <= 0 {
		*interval = 500 * time.Millisecond
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	fmt.Printf("Sensing iniciado em %s (canal=%d, %d MHz, modo=%s, janela=%s, intervalo=%s, calibração=%s, bssid=%q, tx=%q, beacons_only=%v). Mantenha a sala vazia durante a calibração.\n",
		*iface, *channel, *width, *mode, *window, *interval, *calibrate, *bssidStr, targetTX.String(), *beaconsOnly)

	prevState := sensing.StateCalibrating
	var lastPrint time.Time
	buf := make([]byte, 8192)
	for {
		select {
		case <-ctx.Done():
			fmt.Println("\nEncerrando sensing e restaurando interface...")
			return nil
		case now := <-ticker.C:
			snap := det.Evaluate(now)
			stateChanged := snap.State != prevState
			if prevState == sensing.StateCalibrating && snap.State != sensing.StateCalibrating {
				fmt.Print("\a")
				fmt.Println("Calibração concluída! Monitorando ambiente...")
			}
			prevState = snap.State
			if !stateChanged && !lastPrint.IsZero() && now.Sub(lastPrint) < *interval {
				continue
			}
			lastPrint = now
			extras := ""
			if snap.BFIRate > 0 {
				extras += fmt.Sprintf(" | bfi_s=%.3f/%.3f", snap.BFIScore, snap.BFIThreshold)
			}
			if snap.HasChains {
				extras += fmt.Sprintf(" | pres=%.2f/%.2f | sig=%.1fdBm c0/c1=%.0f/%.0f Δ=%+.1f",
					snap.PresenceScore, snap.PresenceThreshold,
					snap.SignalDBm, snap.Chain0, snap.Chain1, snap.ChainDelta)
			} else if snap.RSSIRate > 0 {
				extras += fmt.Sprintf(" | pres=%.2f/%.2f | sig=%.1fdBm",
					snap.PresenceScore, snap.PresenceThreshold, snap.SignalDBm)
			}
			fmt.Printf("[%s] %-11s | modo=%-8s | score=%.3f/%.3f | bfi=%.1f/s | rssi=%.1f/s%s\n",
				now.Format("15:04:05.0"), snap.State, strings.ToUpper(snap.ActiveMode),
				snap.Score, snap.Threshold, snap.BFIRate, snap.RSSIRate, extras)
			if logFile != nil {
				if line, err := json.Marshal(snap); err == nil {
					_, _ = logFile.Write(append(line, '\n'))
				}
			}
		default:
			n, err := src.ReadPacket(buf)
			if err != nil {
				if errors.Is(err, capture.ErrTimeout) {
					continue
				}
				return err
			}
			rt, err := radiotap.Parse(buf[:n])
			if err != nil || rt.BadFCS() {
				continue
			}
			frame, err := dot11.ParseFrame(buf[rt.HeaderLen:n], rt.HasFCS())
			if err != nil || !matchesBSSID(frame, targetBSSID) {
				continue
			}
			now := time.Now()
			if rt.HasSignal && frame.HasAddr2 && (targetTX.IsZero() || frame.Addr2 == targetTX) {
				if !*beaconsOnly || frame.IsBeacon() {
					det.AddRSSI(now, rt.SignalDBm, rt.ChainSignals)
				}
			}
			if rep, ok, err := dot11.ParseBFI(frame); err == nil && ok {
				det.AddBFI(now, rep)
			}
		}
	}
}
