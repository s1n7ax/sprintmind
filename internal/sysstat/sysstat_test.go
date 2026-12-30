package sysstat

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const stat1 = `cpu  100 0 100 700 100 0 0 0 0 0
cpu0 50 0 50 350 50 0 0 0 0 0
intr 1
`

const stat2 = `cpu  250 0 150 750 150 0 0 0 0 0
cpu0 50 0 50 350 50 0 0 0 0 0
`

func TestParseCPUAndPercent(t *testing.T) {
	a, err := parseCPU(strings.NewReader(stat1))
	if err != nil {
		t.Fatal(err)
	}
	if a.busy != 200 || a.total != 1000 {
		t.Fatalf("got %+v, want busy 200 total 1000", a)
	}
	b, err := parseCPU(strings.NewReader(stat2))
	if err != nil {
		t.Fatal(err)
	}
	// busy +200, total +300 → 67 %.
	if p := cpuPercent(a, b); p == nil || *p != 67 {
		t.Fatalf("cpuPercent = %v, want 67", p)
	}
	if p := cpuPercent(b, b); p != nil {
		t.Fatalf("no time passed: want nil, got %d", *p)
	}
	if _, err := parseCPU(strings.NewReader("intr 1\n")); err == nil {
		t.Fatal("want an error without a cpu line")
	}
}

func TestParseRAM(t *testing.T) {
	p, err := parseRAM(strings.NewReader("MemTotal:       2000000 kB\nMemFree:  100 kB\nMemAvailable:    500000 kB\nSwapTotal: 9999999 kB\n"))
	if err != nil || p != (ramUse{used: 1500000 * 1024, total: 2000000 * 1024}) {
		t.Fatalf("parseRAM = %+v, %v; want 1500000 of 2000000 kB", p, err)
	}
	if _, err := parseRAM(strings.NewReader("MemTotal: 2000 kB\n")); err == nil {
		t.Fatal("want an error without MemAvailable")
	}
}

func TestSamplerMissingSources(t *testing.T) {
	dir := t.TempDir()
	var logs bytes.Buffer
	s := &Sampler{
		procStat: filepath.Join(dir, "none"), procMeminfo: filepath.Join(dir, "none"),
		statfs: func(string) (uint64, uint64, error) { return 0, 0, errors.New("not here") },
		Log:    slog.New(slog.NewTextHandler(&logs, nil)),
	}
	s.readDisk()
	s.tick()
	s.tick()
	if l := s.Latest(); l.CPU != nil || l.RAM != nil || l.RAMUsed != nil || l.RAMTotal != nil || l.DiskUsed != nil || l.DiskTotal != nil {
		t.Fatalf("want every value unavailable, got %+v", l)
	}
	// Each unreadable value is logged once, not on every tick.
	if n := strings.Count(logs.String(), "cannot read"); n != 3 {
		t.Fatalf("logged %d warnings, want 3 (cpu, ram, disk):\n%s", n, logs.String())
	}
}

func TestSamplerRun(t *testing.T) {
	dir := t.TempDir()
	stat, mem := filepath.Join(dir, "stat"), filepath.Join(dir, "meminfo")
	// Replaced atomically: a reader never sees a half-written file.
	write := func(p, s string) {
		if err := os.WriteFile(p+".new", []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(p+".new", p); err != nil {
			t.Fatal(err)
		}
	}
	write(stat, stat1)
	write(mem, "MemTotal: 1000 kB\nMemAvailable: 900 kB\n")
	disk := 0
	got := make(chan Sample, 16)
	s := &Sampler{
		Dir: dir, interval: 20 * time.Millisecond, diskInterval: time.Hour,
		procStat: stat, procMeminfo: mem,
		statfs: func(d string) (uint64, uint64, error) {
			if d != dir {
				t.Errorf("statfs on %q, want %q", d, dir)
			}
			disk++
			return 16 << 30, 25 << 30, nil
		},
		Publish: func(s Sample) { got <- s },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()

	first := <-got
	if first.CPU != nil {
		t.Fatalf("first sample: CPU needs two readings, got %d", *first.CPU)
	}
	if first.RAM == nil || *first.RAM != 10 {
		t.Fatalf("first sample RAM = %v, want 10", first.RAM)
	}
	if *first.RAMUsed != 100*1024 || *first.RAMTotal != 1000*1024 {
		t.Fatalf("first sample RAM = %d of %d bytes", *first.RAMUsed, *first.RAMTotal)
	}
	if first.DiskUsed == nil || *first.DiskUsed != 16<<30 || *first.DiskTotal != 25<<30 {
		t.Fatalf("first sample disk = %+v", first)
	}
	write(stat, stat2)
	var second Sample
	for second = range got {
		if second.CPU != nil {
			break
		}
	}
	if *second.CPU != 67 {
		t.Fatalf("CPU = %d, want 67", *second.CPU)
	}
	cancel()
	<-done
	if disk != 1 {
		t.Fatalf("disk read %d times, want once until diskInterval passes", disk)
	}
}

// The header's disk reading is read again within an hour, so it shows space
// freed outside the app (old app versions) within the hour.
func TestDiskReadHourly(t *testing.T) {
	if _, disk := (&Sampler{}).intervals(); disk <= 0 || disk > time.Hour {
		t.Fatalf("the disk is read every %s, want at most an hour", disk)
	}
}

// RefreshDisk reads the disk at once and publishes the new reading.
func TestRefreshDisk(t *testing.T) {
	used := uint64(20 << 30)
	var got []Sample
	s := &Sampler{
		Dir:     t.TempDir(),
		statfs:  func(string) (uint64, uint64, error) { return used, 25 << 30, nil },
		Publish: func(s Sample) { got = append(got, s) },
	}
	s.readDisk()
	used = 5 << 30
	s.RefreshDisk()
	if len(got) != 1 || got[0].DiskUsed == nil || *got[0].DiskUsed != 5<<30 {
		t.Fatalf("published %+v", got)
	}
	if l := s.Latest(); l.DiskUsed == nil || *l.DiskUsed != 5<<30 {
		t.Fatalf("latest = %+v", l)
	}
}

// The history holds one reading per tick, at most an hour back; a disk reading
// between ticks changes the newest one.
func TestHistory(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	used := uint64(20 << 30)
	missing := filepath.Join(t.TempDir(), "none")
	s := &Sampler{
		procStat: missing, procMeminfo: missing,
		statfs: func(string) (uint64, uint64, error) { return used, 25 << 30, nil },
		now:    func() time.Time { return now },
	}
	s.readDisk()
	if h := s.History(); len(h) != 0 {
		t.Fatalf("history before the first tick = %+v", h)
	}
	start := now
	for range 400 {
		s.tick()
		now = now.Add(10 * time.Second)
	}
	now = now.Add(-10 * time.Second) // the last tick
	h := s.History()
	if len(h) != 361 || h[0].At != now.Add(-time.Hour).UnixMilli() || h[360].At != now.UnixMilli() {
		t.Fatalf("%d readings from %d to %d", len(h), h[0].At, h[len(h)-1].At)
	}

	used = 5 << 30
	s.RefreshDisk()
	h = s.History()
	if len(h) != 361 || *h[360].DiskUsed != 5<<30 || *h[359].DiskUsed != 20<<30 {
		t.Fatalf("after a disk refresh: %d readings, last two use %d and %d", len(h), *h[359].DiskUsed, *h[360].DiskUsed)
	}

	// No reading for a while (the server slept): old ones still go.
	now = now.Add(30 * time.Minute)
	if h = s.History(); len(h) != 181 {
		t.Fatalf("%d readings half an hour later, want 181", len(h))
	}

	// The clock is set back: the readings from the future go.
	now = start
	s.tick()
	if h = s.History(); len(h) != 1 || h[0].At != start.UnixMilli() {
		t.Fatalf("after the clock was set back: %+v", h)
	}
}
