package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type nativeMemorySample struct {
	CommitMiB            float64 `json:"privateCommitMiB"`
	PrivateWorkingSetMiB float64 `json:"privateWorkingSetMiB"`
	WorkingSetMiB        float64 `json:"workingSetMiB"`
}
type nativeScenarioResult struct {
	Name    string             `json:"name"`
	Memory  nativeMemorySample `json:"memory"`
	Runtime json.RawMessage    `json:"runtime"`
	Frame   map[string]any     `json:"frame,omitempty"`
}
type nativeAcceptanceResult struct {
	Executable       string                 `json:"executable"`
	PID              int                    `json:"pid"`
	Started          string                 `json:"started"`
	IdleTrim         bool                   `json:"idleTrim"`
	Samples          []nativeScenarioResult `json:"samples"`
	WarmShowMS       []float64              `json:"warmShowMS"`
	ReclaimedShowMS  []float64              `json:"reclaimedShowMS"`
	SearchMS         []float64              `json:"searchMS"`
	ScrollMS         []float64              `json:"scrollMS"`
	ActivePeak       nativeMemorySample     `json:"activePeak"`
	OCRPeak          nativeMemorySample     `json:"ocrProcessTreePeak"`
	OCRMaxProcesses  int                    `json:"ocrMaxProcesses"`
	OCRDurationMS    float64                `json:"ocrDurationMS"`
	IdleCPUPercent   float64                `json:"idleCPUPercentSingleCore"`
	CycleCount       int                    `json:"cycleCount"`
	LongIdleSamples  []nativeMemorySample   `json:"longIdleSamples,omitempty"`
	TimingScope      string                 `json:"timingScope"`
	BuildSHA256      string                 `json:"buildSHA256"`
	ShutdownVerified bool                   `json:"shutdownVerified"`
}

// Opt-in real-process acceptance. Uses the synthetic database prepared by
// TestSeedNativeDemo, never modifies the real startup entry or clipboard.
func TestNativePerformanceAcceptance(t *testing.T) {
	executable := os.Getenv("CLIPBOX_NATIVE_EXE")
	dir := os.Getenv("CLIPBOX_NATIVE_DATA")
	if executable == "" || dir == "" {
		t.Skip("set CLIPBOX_NATIVE_EXE and CLIPBOX_NATIVE_DATA")
	}
	before := startupRegistryValue()
	token := rand.Text()
	cmd := exec.Command(executable, "--isolated", "--hidden", "--data-dir", dir)
	cmd.Env = append(os.Environ(), "CLIPBOX_ISOLATED_TOKEN="+token, "CLIPBOX_TEST_NOFOCUS=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	stderr, err := os.Create(filepath.Join(dir, "acceptance-stderr.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	path, _, _ := userPipe(dir)
	client := &ipcClient{path: path, token: token}
	call := func(method string, args ...any) json.RawMessage {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		data, err := client.request(ctx, method, args...)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return data
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = client.request(ctx, "QuitApp")
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		if startupRegistryValue() != before {
			t.Error("startup registration was modified")
		}
	})
	deadline := time.Now().Add(8 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, err := client.request(ctx, "__ping")
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup timeout")
		}
		time.Sleep(25 * time.Millisecond)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	result := nativeAcceptanceResult{Executable: executable, PID: cmd.Process.Pid, Started: time.Now().Format(time.RFC3339), IdleTrim: os.Getenv("CLIPBOX_DISABLE_IDLE_TRIM") != "1"}
	file, err := os.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	_, hashErr := io.Copy(digest, file)
	file.Close()
	if hashErr != nil {
		t.Fatal(hashErr)
	}
	result.BuildSHA256 = hex.EncodeToString(digest.Sum(nil))
	result.TimingScope = "dispatch-to-compositor"
	if os.Getenv("CLIPBOX_NO_COMPOSITION_WAIT") == "1" {
		result.TimingScope = "dispatch-to-render-only"
	}
	measure := func() nativeMemorySample {
		sample, err := readNativeMemory(handle)
		if err != nil {
			t.Fatal(err)
		}
		return sample
	}
	scenario := func(s nativeScenario) map[string]any {
		var frame map[string]any
		if err := json.Unmarshal(call("__scenario", s), &frame); err != nil {
			t.Fatal(err)
		}
		if errorMessage, ok := frame["error"]; ok {
			t.Fatalf("%s: %v", s.Action, errorMessage)
		}
		return frame
	}
	sample := func(name string, frame map[string]any) {
		time.Sleep(120 * time.Millisecond)
		r := nativeScenarioResult{Name: name, Memory: measure(), Runtime: call("GetRuntimeInfo"), Frame: frame}
		result.Samples = append(result.Samples, r)
		t.Logf("%s: commit %.1f MiB, private WS %.1f MiB", name, r.Memory.CommitMiB, r.Memory.PrivateWorkingSetMiB)
	}
	time.Sleep(900 * time.Millisecond)
	sample("hidden_before_reclaim", nil)
	time.Sleep(2200 * time.Millisecond)
	sample("hidden_after_reclaim", nil)
	peakStop := make(chan struct{})
	peakDone := make(chan nativeMemorySample, 1)
	go func() {
		var peak nativeMemorySample
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-peakStop:
				peakDone <- peak
				return
			case <-ticker.C:
				s, err := readNativeMemory(handle)
				if err == nil {
					peak.CommitMiB = max(peak.CommitMiB, s.CommitMiB)
					peak.PrivateWorkingSetMiB = max(peak.PrivateWorkingSetMiB, s.PrivateWorkingSetMiB)
					peak.WorkingSetMiB = max(peak.WorkingSetMiB, s.WorkingSetMiB)
				}
			}
		}
	}()
	frame := scenario(nativeScenario{Action: "list"})
	var initialWindow struct{ WindowVisible bool }
	if err := json.Unmarshal(call("GetRuntimeInfo"), &initialWindow); err != nil || !initialWindow.WindowVisible {
		t.Fatalf("hidden process launch ignored the first show: %+v, %v", initialWindow, err)
	}
	sample("list", frame)
	for i := 0; i < 30; i++ {
		call("HideWindow")
		time.Sleep(30 * time.Millisecond)
		frame = scenario(nativeScenario{Action: "show"})
		result.WarmShowMS = append(result.WarmShowMS, frame["dispatchToFrameMS"].(float64))
	}
	for i := 0; i < 5; i++ {
		call("HideWindow")
		time.Sleep(2900 * time.Millisecond)
		frame = scenario(nativeScenario{Action: "show"})
		result.ReclaimedShowMS = append(result.ReclaimedShowMS, frame["dispatchToFrameMS"].(float64))
	}
	for i := 0; i < 30; i++ {
		query := []string{"项目", "记录 00", "欢迎", "开发", "不存在的关键词"}[i%5]
		frame = scenario(nativeScenario{Action: "search", Query: query})
		result.SearchMS = append(result.SearchMS, frame["dispatchToFrameMS"].(float64))
	}
	scenario(nativeScenario{Action: "list"})
	cycles := 20
	if configured, err := strconv.Atoi(os.Getenv("CLIPBOX_NATIVE_CYCLES")); err == nil && configured > 0 && configured <= 500 {
		cycles = configured
	}
	result.CycleCount = cycles
	for i := 0; i < 20; i++ {
		frame = scenario(nativeScenario{Action: "scroll", Index: (i * 7) % 48})
		result.ScrollMS = append(result.ScrollMS, frame["dispatchToFrameMS"].(float64))
	}
	scenario(nativeScenario{Action: "search", Query: "4K", Filter: "image"})
	frame = scenario(nativeScenario{Action: "detail", Index: 0})
	if frame["imageLoaded"] != true {
		t.Fatal("4K preview missing")
	}
	sample("4k_preview", frame)
	frame = scenario(nativeScenario{Action: "settings", Tab: "general"})
	sample("settings_general", frame)
	frame = scenario(nativeScenario{Action: "settings", Tab: "storage"})
	sample("settings_storage", frame)
	frame = scenario(nativeScenario{Action: "settings", Tab: "tools"})
	sample("settings_tools", frame)
	for i := 0; i < cycles; i++ {
		scenario(nativeScenario{Action: "back"})
		scenario(nativeScenario{Action: "search", Query: "4K", Filter: "image"})
		scenario(nativeScenario{Action: "detail", Index: 0})
		scenario(nativeScenario{Action: "settings", Tab: "tools"})
	}
	sample(fmt.Sprintf("after_%d_image_settings_cycles", cycles), nil)
	close(peakStop)
	result.ActivePeak = <-peakDone
	if os.Getenv("CLIPBOX_TEST_OCR") == "1" {
		scenario(nativeScenario{Action: "back"})
		scenario(nativeScenario{Action: "search", Query: "OCR accuracy", Filter: "image"})
		scenario(nativeScenario{Action: "detail", Index: 0})
		start := time.Now()
		scenario(nativeScenario{Action: "ocr"})
		for {
			memory, count := nativeTreeMemory(uint32(cmd.Process.Pid))
			result.OCRPeak.CommitMiB = max(result.OCRPeak.CommitMiB, memory.CommitMiB)
			result.OCRPeak.PrivateWorkingSetMiB = max(result.OCRPeak.PrivateWorkingSetMiB, memory.PrivateWorkingSetMiB)
			result.OCRPeak.WorkingSetMiB = max(result.OCRPeak.WorkingSetMiB, memory.WorkingSetMiB)
			result.OCRMaxProcesses = max(result.OCRMaxProcesses, count)
			var state struct {
				Busy             bool
				Status           string
				ResultCharacters int
			}
			_ = json.Unmarshal(call("GetRuntimeInfo"), &state)
			if !state.Busy {
				t.Logf("OCR result: %s", state.Status)
				if state.ResultCharacters < 15 {
					t.Fatalf("OCR did not return fixture text: %+v", state)
				}
				break
			}
			if time.Since(start) > 70*time.Second {
				t.Fatal("OCR timed out")
			}
			time.Sleep(25 * time.Millisecond)
		}
		result.OCRDurationMS = float64(time.Since(start).Microseconds()) / 1000
		t.Logf("OCR process-tree peak: %.1f MiB private WS, %.1f MiB commit, %d processes, %.0fms", result.OCRPeak.PrivateWorkingSetMiB, result.OCRPeak.CommitMiB, result.OCRMaxProcesses, result.OCRDurationMS)
	}
	scenario(nativeScenario{Action: "list"})
	call("HideWindow")
	time.Sleep(3 * time.Second)
	sample("hidden_after_all", nil)
	cpuStart := nativeCPUTime(handle)
	start := time.Now()
	time.Sleep(5 * time.Second)
	result.IdleCPUPercent = float64(nativeCPUTime(handle)-cpuStart) / float64(time.Since(start)) * 100
	if seconds, err := strconv.Atoi(os.Getenv("CLIPBOX_NATIVE_IDLE_SECONDS")); err == nil && seconds > 0 && seconds <= 600 {
		for elapsed := 0; elapsed < seconds; elapsed += 10 {
			time.Sleep(time.Duration(min(10, seconds-elapsed)) * time.Second)
			result.LongIdleSamples = append(result.LongIdleSamples, measure())
			if elapsed%60 == 0 {
				t.Logf("idle %ds: %.2f MiB private WS", elapsed+10, result.LongIdleSamples[len(result.LongIdleSamples)-1].PrivateWorkingSetMiB)
			}
		}
	}
	t.Logf("Idle CPU %.3f%%; warm P95 %.1fms; reclaimed P95 %.1fms; search P95 %.1fms; scroll P95 %.1fms", result.IdleCPUPercent, nativePercentile(result.WarmShowMS, .95), nativePercentile(result.ReclaimedShowMS, .95), nativePercentile(result.SearchMS, .95), nativePercentile(result.ScrollMS, .95))
	call("QuitApp")
	select {
	case <-done:
		result.ShutdownVerified = true
	case <-time.After(4 * time.Second):
		t.Fatal("native shutdown did not join workers in 4s")
	}
	out := os.Getenv("CLIPBOX_NATIVE_REPORT")
	if out != "" {
		data, _ := json.MarshalIndent(result, "", "  ")
		if err := os.WriteFile(out, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func nativePercentile(values []float64, p float64) float64 {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	if len(sorted) == 0 {
		return 0
	}
	return sorted[max(0, min(len(sorted)-1, int(math.Ceil(float64(len(sorted))*p))-1))]
}

func nativeTreeMemory(root uint32) (nativeMemorySample, int) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nativeMemorySample{}, 0
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	parents := make(map[uint32]uint32)
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	family := map[uint32]bool{root: true}
	for changed := true; changed; {
		changed = false
		for pid, parent := range parents {
			if !family[pid] && family[parent] {
				family[pid] = true
				changed = true
			}
		}
	}
	var total nativeMemorySample
	count := 0
	for pid := range family {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, pid)
		if err != nil {
			continue
		}
		m, err := readNativeMemory(h)
		windows.CloseHandle(h)
		if err == nil {
			count++
			total.CommitMiB += m.CommitMiB
			total.PrivateWorkingSetMiB += m.PrivateWorkingSetMiB
			total.WorkingSetMiB += m.WorkingSetMiB
		}
	}
	return total, count
}

var nativeProcessMemory = syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

func readNativeMemory(handle windows.Handle) (nativeMemorySample, error) {
	var counters struct {
		Size, Faults                                                                                                                             uint32
		PeakWorkingSet, WorkingSet, PagedPeak, Paged, NonPagedPeak, NonPaged, Commit, PeakCommit, PrivateCommit, PrivateWorkingSet, SharedCommit uintptr
	}
	counters.Size = uint32(unsafe.Sizeof(counters))
	ok, _, err := nativeProcessMemory.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters)), uintptr(counters.Size))
	if ok == 0 {
		return nativeMemorySample{}, fmt.Errorf("GetProcessMemoryInfo: %w", err)
	}
	const mib = 1024 * 1024
	return nativeMemorySample{float64(counters.PrivateCommit) / mib, float64(counters.PrivateWorkingSet) / mib, float64(counters.WorkingSet) / mib}, nil
}

func nativeCPUTime(handle windows.Handle) time.Duration {
	var creation, exit, kernel, user windows.Filetime
	_ = windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user)
	k := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)
	u := uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
	return time.Duration((k + u) * 100)
}
