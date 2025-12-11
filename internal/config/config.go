package config

import (
	"os"
	"time"
)

type Config struct {
	Namespace     string
	PodFilter     string
	CheckInterval time.Duration
	MetricsPort   string
	KubeContext   string
	SilenceWindow time.Duration
	RestartAfter  time.Duration // If > 0, pods silent for this duration will be restarted
}

func Load() *Config {
	return &Config{
		Namespace:     getEnv("NAMESPACE", "services"),
		PodFilter:     getEnv("POD_FILTER", "kuma"),
		CheckInterval: getEnvDuration("CHECK_INTERVAL", 10*time.Minute),
		MetricsPort:   getEnv("METRICS_PORT", "9090"),
		KubeContext:   getEnv("KUBE_CONTEXT", ""),
		SilenceWindow: getEnvDuration("SILENCE_WINDOW", 10*time.Minute),
		RestartAfter:  getEnvDuration("RESTART_AFTER", 1*time.Hour), // set to 0 to disable
	}
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func getEnvDuration(key string, defaultVal time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return defaultVal
		}
		return d
	}
	return defaultVal
}
