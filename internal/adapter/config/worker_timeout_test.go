package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// limits.worker_timeout_minutes defaults to 30, the user config may raise it
// up to 1440, and a shared project config may only lower it.
func TestWorkerTimeoutMinutes(t *testing.T) {
	cases := []struct {
		name, user, project string
		want                int
		notices             []string
	}{
		{name: "default", want: 30},
		{name: "user raises it", user: "limits: {worker_timeout_minutes: 180}\n", want: 180},
		{name: "user at most", user: "limits: {worker_timeout_minutes: 1440}\n", want: 1440},
		{name: "project lowers it", project: "limits: {worker_timeout_minutes: 10}\n", want: 10},
		{name: "project may not raise it", user: "limits: {worker_timeout_minutes: 60}\n", project: "limits: {worker_timeout_minutes: 240}\n", want: 60, notices: []string{"limits.worker_timeout_minutes"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := isolatedRoot(t)
			if c.user != "" {
				writeConfig(t, userConfigPath(t), c.user)
			}
			if c.project != "" {
				writeConfig(t, filepath.Join(root, ".duolog", "config.yaml"), c.project)
			}
			cfg, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Limits.WorkerTimeoutMinutes != c.want || cfg.Limits.WorkerTimeout() != time.Duration(c.want)*time.Minute {
				t.Fatalf("worker_timeout_minutes = %d, want %d", cfg.Limits.WorkerTimeoutMinutes, c.want)
			}
			if got := noticeKeys(cfg.Notices); !slices.Equal(got, c.notices) {
				t.Fatalf("notices %v, want %v", got, c.notices)
			}
		})
	}
	for _, text := range []string{
		"limits: {worker_timeout_minutes: 0}",
		"limits: {worker_timeout_minutes: -5}",
		"limits: {worker_timeout_minutes: 1441}",
		"limits: {worker_timeout_minutes: 2.5}",
		"limits: {worker_timeout_minutes: long}",
	} {
		root := isolatedRoot(t)
		writeConfig(t, userConfigPath(t), text+"\n")
		if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "limits.worker_timeout_minutes") {
			t.Errorf("%s: got %v, want an error naming the key", text, err)
		}
	}
	s := paidSchema(t)
	for _, text := range []string{"limits: {worker_timeout_minutes: 0}", "limits: {worker_timeout_minutes: 1441}"} {
		if err := schemaValidates(t, s, text); err == nil {
			t.Errorf("schema accepted %s", text)
		}
	}
	if err := schemaValidates(t, s, "limits: {worker_timeout_minutes: 1440}"); err != nil {
		t.Errorf("schema rejected the maximum: %v", err)
	}
}
