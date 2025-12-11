package monitor

import (
	"context"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"spc/internal/config"
	"spc/internal/metrics"
)

// Monitor defines the interface for pod monitoring
type Monitor interface {
	Check(ctx context.Context) error
	Start(ctx context.Context)
}

// PodMonitor implements Monitor for checking silent pods
type PodMonitor struct {
	client  kubernetes.Interface
	config  *config.Config
	metrics *metrics.Metrics
}

// LogInfo holds parsed log information
type LogInfo struct {
	LastLine  string
	Timestamp time.Time
	Age       time.Duration
	HasTime   bool
}

// New creates a new PodMonitor
func New(client kubernetes.Interface, cfg *config.Config, m *metrics.Metrics) Monitor {
	return &PodMonitor{
		client:  client,
		config:  cfg,
		metrics: m,
	}
}

// Start begins the monitoring loop
func (p *PodMonitor) Start(ctx context.Context) {
	// Initial check
	go func() {
		if err := p.Check(ctx); err != nil {
			log.Printf("ERROR: Initial check failed: %v", err)
		}
	}()

	ticker := time.NewTicker(p.config.CheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("Monitor stopped")
			return
		case <-ticker.C:
			go func() {
				if err := p.Check(ctx); err != nil {
					log.Printf("ERROR: Check failed: %v", err)
				}
			}()
		}
	}
}

// Check performs a single check of all matching pods
func (p *PodMonitor) Check(ctx context.Context) error {
	start := time.Now()

	pods, err := p.client.CoreV1().Pods(p.config.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		p.metrics.CheckErrors.Inc()
		return fmt.Errorf("failed to list pods: %w", err)
	}

	p.metrics.Reset()

	var silentCount, checkedCount, restartedCount int

	for _, pod := range pods.Items {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if !strings.Contains(pod.Name, p.config.PodFilter) {
			continue
		}

		if pod.Status.Phase != corev1.PodRunning {
			continue
		}

		checkedCount++

		var shouldRestart bool
		var maxAge time.Duration

		for _, container := range pod.Spec.Containers {
			info, err := p.getContainerLogInfo(ctx, pod.Name, container.Name)
			if err != nil {
				log.Printf("ERROR: Failed to check logs for %s/%s: %v", pod.Name, container.Name, err)
				p.metrics.CheckErrors.Inc()
				continue
			}

			// Set age metric
			if info.HasTime {
				p.metrics.SetLastLogAge(pod.Name, p.config.Namespace, container.Name, info.Age.Seconds())
				if info.Age > maxAge {
					maxAge = info.Age
				}
			}

			// Check if silent
			isSilent := info.Age > p.config.SilenceWindow
			if isSilent {
				silentCount++
				p.metrics.SetSilent(pod.Name, p.config.Namespace, container.Name)
				log.Printf("SILENT: %s/%s last log %s ago | %s",
					pod.Name, container.Name, formatDuration(info.Age), truncate(info.LastLine, 150))

				// Check if should restart
				if p.config.RestartAfter > 0 && info.Age > p.config.RestartAfter {
					shouldRestart = true
				}
			} else {
				p.metrics.SetActive(pod.Name, p.config.Namespace, container.Name)
				log.Printf("ACTIVE: %s/%s last log %s ago",
					pod.Name, container.Name, formatDuration(info.Age))
			}
		}

		// Restart pod if any container exceeded the restart threshold
		if shouldRestart {
			if err := p.restartPod(ctx, pod.Name); err != nil {
				log.Printf("ERROR: Failed to restart pod %s: %v", pod.Name, err)
				p.metrics.CheckErrors.Inc()
			} else {
				restartedCount++
				p.metrics.PodsRestarted.Inc()
				log.Printf("RESTARTED: %s (silent for %s, threshold %s)",
					pod.Name, formatDuration(maxAge), formatDuration(p.config.RestartAfter))
			}
		}
	}

	p.metrics.SilentPodsTotal.Set(float64(silentCount))
	p.metrics.LastCheckTimestamp.Set(float64(time.Now().Unix()))
	p.metrics.CheckDuration.Observe(time.Since(start).Seconds())

	log.Printf("Check complete: %d pods checked, %d silent containers, %d restarted (took %s)",
		checkedCount, silentCount, restartedCount, time.Since(start).Round(time.Millisecond))

	return nil
}

// restartPod deletes a pod to trigger a restart via its controller
func (p *PodMonitor) restartPod(ctx context.Context, podName string) error {
	return p.client.CoreV1().Pods(p.config.Namespace).Delete(ctx, podName, metav1.DeleteOptions{})
}

func (p *PodMonitor) getContainerLogInfo(ctx context.Context, podName, containerName string) (*LogInfo, error) {
	opts := &corev1.PodLogOptions{
		Container:  containerName,
		TailLines:  ptr(int64(1)),
		Timestamps: true, // Request k8s to prepend timestamps
	}

	req := p.client.CoreV1().Pods(p.config.Namespace).GetLogs(podName, opts)
	stream, err := req.Stream(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get log stream: %w", err)
	}
	defer stream.Close()

	data, err := io.ReadAll(stream)
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("failed to read logs: %w", err)
	}

	line := strings.TrimSpace(string(data))
	if line == "" {
		return &LogInfo{
			LastLine: "(no logs)",
			HasTime:  false,
		}, nil
	}

	// Parse timestamp from log line
	ts, logContent := parseLogTimestamp(line)

	info := &LogInfo{
		LastLine: logContent,
	}

	if !ts.IsZero() {
		info.Timestamp = ts
		info.Age = time.Since(ts)
		info.HasTime = true
	}

	return info, nil
}

// parseLogTimestamp extracts timestamp from log line
// Kubernetes timestamps format (when Timestamps: true): "2025-12-10T12:00:00.000000000Z log content"
func parseLogTimestamp(line string) (time.Time, string) {
	// K8s timestamp format with Timestamps: true
	// Format: "2006-01-02T15:04:05.999999999Z <log content>"
	if len(line) > 30 && line[4] == '-' && line[10] == 'T' {
		tsStr := line[:30] // RFC3339Nano prefix
		if idx := strings.Index(tsStr, "Z"); idx > 0 {
			tsStr = line[:idx+1]
		}
		if ts, err := time.Parse(time.RFC3339Nano, tsStr); err == nil {
			content := strings.TrimSpace(line[len(tsStr):])
			return ts, content
		}
	}

	// Try common timestamp patterns in log content
	patterns := []struct {
		regex  *regexp.Regexp
		layout string
	}{
		{regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))\s`), time.RFC3339Nano},
		{regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(?:\.\d+)?)\s`), "2006-01-02 15:04:05.999999999"},
		{regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})\s`), "2006/01/02 15:04:05"},
		{regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})\]`), "2006-01-02 15:04:05"},
	}

	for _, p := range patterns {
		if matches := p.regex.FindStringSubmatch(line); len(matches) > 1 {
			if ts, err := time.Parse(p.layout, matches[1]); err == nil {
				// Handle year-less or timezone-less timestamps
				if ts.Year() == 0 {
					ts = ts.AddDate(time.Now().Year(), 0, 0)
				}
				if ts.Location() == time.UTC && !strings.Contains(matches[1], "Z") && !strings.Contains(matches[1], "+") {
					ts = ts.In(time.Local)
				}
				return ts, line
			}
		}
	}

	return time.Time{}, line
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.0fs", d.Seconds())
	}
	if d < time.Hour {
		return fmt.Sprintf("%.1fm", d.Minutes())
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%.1fh", d.Hours())
	}
	return fmt.Sprintf("%.1fd", d.Hours()/24)
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func ptr[T any](v T) *T {
	return &v
}
