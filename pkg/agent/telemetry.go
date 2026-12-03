package agent

import (
	"context"
	"sync"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

type Sampler interface {
	Sample(ctx context.Context) (agentapi.Sample, error)
}

type HostSampler struct {
	DiskPath string
}

func (h HostSampler) Sample(ctx context.Context) (agentapi.Sample, error) {
	var s agentapi.Sample
	if pct, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(pct) > 0 {
		s.CPUPct = min(max(pct[0], 0), 100)
	}
	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return s, err
	}
	s.MemBytes, s.MemTotal = vm.Used, vm.Total
	if h.DiskPath != "" {
		if du, err := disk.UsageWithContext(ctx, h.DiskPath); err == nil {
			s.DiskBytes = du.Used
		}
	}
	if io, err := net.IOCountersWithContext(ctx, false); err == nil && len(io) > 0 {
		s.NetRxBytes, s.NetTxBytes = io[0].BytesRecv, io[0].BytesSent
	}
	return s, nil
}

type telemetryBuffer struct {
	mu      sync.Mutex
	samples []agentapi.Sample
	max     int
}

func (b *telemetryBuffer) add(s agentapi.Sample) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.samples = append(b.samples, s)
	if b.max > 0 && len(b.samples) > b.max {
		b.samples = append([]agentapi.Sample(nil), b.samples[len(b.samples)-b.max:]...)
	}
}

func (b *telemetryBuffer) take() []agentapi.Sample {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.samples
	b.samples = nil
	return s
}

func (b *telemetryBuffer) putBack(s []agentapi.Sample) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.samples = append(s, b.samples...)
	if b.max > 0 && len(b.samples) > b.max {
		b.samples = append([]agentapi.Sample(nil), b.samples[len(b.samples)-b.max:]...)
	}
}

func Batches(samples []agentapi.Sample, size int) [][]agentapi.Sample {
	if size <= 0 {
		size = agentapi.MaxTelemetryBatch
	}
	var out [][]agentapi.Sample
	for len(samples) > 0 {
		n := min(size, len(samples))
		out = append(out, samples[:n:n])
		samples = samples[n:]
	}
	return out
}
