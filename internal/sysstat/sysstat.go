// Package sysstat samples the server's CPU, memory and disk use for the
// header and its detail view. Only the last hour is kept, in memory: it starts
// empty after a restart.
package sysstat

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sample is one reading. A nil field could not be read.
type Sample struct {
	At        int64   `json:"at"`        // when CPU and RAM were read, Unix milliseconds; 0 before the first reading
	CPU       *int    `json:"cpu"`       // whole-machine CPU use, percent
	RAM       *int    `json:"ram"`       // memory in use, (MemTotal − MemAvailable) / MemTotal, percent
	RAMUsed   *uint64 `json:"ramUsed"`   // the same memory in bytes
	RAMTotal  *uint64 `json:"ramTotal"`  // MemTotal in bytes
	DiskUsed  *uint64 `json:"diskUsed"`  // bytes used on the data directory's file system
	DiskTotal *uint64 `json:"diskTotal"` // that file system's size in bytes
}

// Sampler reads CPU and RAM every 10 s and the disk every hour,
// keeps the samples of the last hour and hands each new one to Publish.
type Sampler struct {
	Dir     string       // the directory whose file system is measured
	Publish func(Sample) // called after each sample; may be nil
	Log     *slog.Logger // warns when a value becomes unreadable; may be nil

	// Set only by tests.
	interval     time.Duration // CPU and RAM; 10 s when zero
	diskInterval time.Duration // disk; defaultDiskInterval when zero
	procStat     string        // default /proc/stat
	procMeminfo  string        // default /proc/meminfo
	statfs       func(dir string) (used, total uint64, err error)
	now          func() time.Time // default time.Now

	mu      sync.Mutex
	latest  Sample
	history []Sample // one per tick, oldest first; see trim
	prev    *cpuTimes
	failed  map[string]bool // values whose last read failed, so each failure is logged once
}

// Latest returns the most recent sample.
func (s *Sampler) Latest() Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest
}

// History returns the readings of the last hour, oldest first.
func (s *Sampler) History() []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trim(s.clock())
	return slices.Clone(s.history)
}

// historySpan is how far back History goes.
const historySpan = time.Hour

// trim drops the readings older than historySpan, and those from the future,
// which exist when the server's clock was set back; s.mu is held.
func (s *Sampler) trim(now time.Time) {
	from, to := now.Add(-historySpan).UnixMilli(), now.UnixMilli()
	s.history = slices.DeleteFunc(s.history, func(h Sample) bool { return h.At < from || h.At > to })
}

func (s *Sampler) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// Default sampling intervals. The disk is read every hour so the header
// shows space freed outside the app (the Nix store clean-up after a deploy)
// within the hour; a statfs call costs nothing.
const (
	defaultInterval     = 10 * time.Second
	defaultDiskInterval = time.Hour
)

// intervals returns how often CPU and RAM, and the disk, are read.
func (s *Sampler) intervals() (interval, diskInterval time.Duration) {
	interval, diskInterval = s.interval, s.diskInterval
	if interval <= 0 {
		interval = defaultInterval
	}
	if diskInterval <= 0 {
		diskInterval = defaultDiskInterval
	}
	return interval, diskInterval
}

// Run samples until ctx ends: the disk and a first CPU reading at once, then
// CPU and RAM every 10 s and the disk every hour.
func (s *Sampler) Run(ctx context.Context) {
	interval, diskInterval := s.intervals()
	s.readDisk()
	s.tick()
	t := time.NewTicker(interval)
	defer t.Stop()
	d := time.NewTicker(diskInterval)
	defer d.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.C:
			s.readDisk()
		case <-t.C:
			s.tick()
		}
	}
}

// tick reads CPU and RAM and publishes the new sample.
func (s *Sampler) tick() {
	cur, cpuErr := readCPU(s.path(s.procStat, "/proc/stat"))
	ram, ramErr := readRAM(s.path(s.procMeminfo, "/proc/meminfo"))
	s.mu.Lock()
	s.note("cpu", cpuErr)
	s.note("ram", ramErr)
	s.latest.CPU = nil
	if cpuErr == nil {
		if s.prev != nil {
			s.latest.CPU = cpuPercent(*s.prev, cur)
		}
		s.prev = &cur
	} else {
		s.prev = nil
	}
	s.latest.RAM, s.latest.RAMUsed, s.latest.RAMTotal = nil, nil, nil
	if ramErr == nil {
		p := percent(ram.used, ram.total)
		s.latest.RAM, s.latest.RAMUsed, s.latest.RAMTotal = &p, &ram.used, &ram.total
	}
	now := s.clock()
	s.latest.At = now.UnixMilli()
	sample := s.latest
	s.trim(now)
	s.history = append(s.history, sample)
	s.mu.Unlock()
	if s.Publish != nil {
		s.Publish(sample)
	}
}

// RefreshDisk reads the disk now, outside the hourly reading, and publishes
// the new sample: called after the app deleted files.
func (s *Sampler) RefreshDisk() {
	s.readDisk()
	if s.Publish != nil {
		s.Publish(s.Latest())
	}
}

// readDisk reads the data directory's file system; published with the next
// tick. Between ticks it updates the newest reading instead of adding one.
func (s *Sampler) readDisk() {
	statfs := s.statfs
	if statfs == nil {
		statfs = diskUsage
	}
	used, total, err := statfs(s.Dir)
	if err == nil && total == 0 {
		err = errors.New("file system reports a size of 0")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("disk", err)
	s.latest.DiskUsed, s.latest.DiskTotal = nil, nil
	if err == nil {
		s.latest.DiskUsed, s.latest.DiskTotal = &used, &total
	}
	if n := len(s.history); n > 0 {
		s.history[n-1] = s.latest
	}
}

// note logs a value that just became unreadable; s.mu is held.
func (s *Sampler) note(what string, err error) {
	if s.failed == nil {
		s.failed = map[string]bool{}
	}
	if err != nil && !s.failed[what] && s.Log != nil {
		s.Log.Warn("server load: cannot read; the header shows an empty bar", "value", what, "err", err)
	}
	s.failed[what] = err != nil
}

func (s *Sampler) path(p, def string) string {
	if p == "" {
		return def
	}
	return p
}

// cpuTimes is the aggregate "cpu" line of /proc/stat, in clock ticks.
type cpuTimes struct{ busy, total uint64 }

func readCPU(path string) (cpuTimes, error) {
	f, err := os.Open(path)
	if err != nil {
		return cpuTimes{}, err
	}
	defer f.Close()
	return parseCPU(f)
}

// parseCPU reads the first "cpu " line: user nice system idle iowait irq
// softirq steal (guest time is already counted in user and nice). Busy is
// everything but idle and iowait.
func parseCPU(r io.Reader) (cpuTimes, error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var t cpuTimes
		for i, v := range f[1:] {
			if i >= 8 {
				break
			}
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return cpuTimes{}, err
			}
			t.total += n
			if i != 3 && i != 4 { // idle, iowait
				t.busy += n
			}
		}
		return t, nil
	}
	if err := sc.Err(); err != nil {
		return cpuTimes{}, err
	}
	return cpuTimes{}, errors.New("no cpu line in /proc/stat")
}

// cpuPercent is the busy share between two readings; nil when no time passed.
func cpuPercent(a, b cpuTimes) *int {
	if b.total <= a.total || b.busy < a.busy {
		return nil
	}
	p := percent(b.busy-a.busy, b.total-a.total)
	return &p
}

// ramUse is the memory in use and the whole memory, in bytes.
type ramUse struct{ used, total uint64 }

func readRAM(path string) (ramUse, error) {
	f, err := os.Open(path)
	if err != nil {
		return ramUse{}, err
	}
	defer f.Close()
	return parseRAM(f)
}

// parseRAM returns MemTotal − MemAvailable of MemTotal, the way free counts
// used memory (reclaimable cache counts as free, swap is out).
func parseRAM(r io.Reader) (ramUse, error) {
	var total, avail uint64
	var haveTotal, haveAvail bool
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total, haveTotal = parseKB(f[1])
		case "MemAvailable:":
			avail, haveAvail = parseKB(f[1])
		}
	}
	if err := sc.Err(); err != nil {
		return ramUse{}, err
	}
	if !haveTotal || !haveAvail || total == 0 || avail > total {
		return ramUse{}, errors.New("no MemTotal or MemAvailable in /proc/meminfo")
	}
	return ramUse{used: (total - avail) * 1024, total: total * 1024}, nil
}

func parseKB(v string) (uint64, bool) {
	n, err := strconv.ParseUint(v, 10, 64)
	return n, err == nil
}

// percent rounds part/whole to a whole percentage.
func percent(part, whole uint64) int {
	return int((float64(part)/float64(whole))*100 + 0.5)
}
