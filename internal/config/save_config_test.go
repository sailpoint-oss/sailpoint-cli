package config

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/viper"
)

func TestSaveConfig_ConcurrentReadersNeverSeeTruncatedConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	viper.Reset()
	t.Cleanup(viper.Reset)

	if err := InitConfig(); err != nil {
		t.Fatalf("InitConfig: %v", err)
	}
	viper.Set("activeenvironment", "prod")
	viper.Set("environments.prod.baseurl", "https://prod.api.identitynow.com")
	viper.Set("environments.prod.tenanturl", "https://prod.identitynow.com")
	viper.Set("environments.sandbox.baseurl", "https://sandbox.api.identitynow.com")
	viper.Set("environments.sandbox.tenanturl", "https://sandbox.identitynow.com")

	if err := SaveConfig(); err != nil {
		t.Fatalf("initial SaveConfig: %v", err)
	}

	cfgPath := filepath.Join(home, configFolder, configYamlFile)

	var done atomic.Bool
	var truncated atomic.Int64
	var missingEnvs atomic.Int64
	var wg sync.WaitGroup

	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !done.Load() {
				data, err := os.ReadFile(cfgPath)
				if err != nil {
					truncated.Add(1)
					continue
				}
				if len(bytes.TrimSpace(data)) == 0 {
					truncated.Add(1)
					continue
				}
				v := viper.New()
				v.SetConfigType("yaml")
				if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
					truncated.Add(1)
					continue
				}
				envs := v.GetStringMap("environments")
				if _, ok := envs["prod"]; !ok {
					missingEnvs.Add(1)
				}
				if _, ok := envs["sandbox"]; !ok {
					missingEnvs.Add(1)
				}
			}
		}()
	}

	for i := range 300 {
		viper.Set("debug", i%2 == 0)
		if err := SaveConfig(); err != nil {
			done.Store(true)
			wg.Wait()
			t.Fatalf("SaveConfig iteration %d: %v", i, err)
		}
	}

	done.Store(true)
	wg.Wait()

	if got := truncated.Load(); got > 0 {
		t.Fatalf("concurrent readers observed %d truncated/unreadable config.yaml reads", got)
	}
	if got := missingEnvs.Load(); got > 0 {
		t.Fatalf("concurrent readers observed %d reads missing configured environments", got)
	}

	// Ensure no temporary files remain in the config directory.
	entries, err := os.ReadDir(filepath.Join(home, configFolder))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != configYamlFile {
		t.Fatalf("expected only %s in config dir, got %d entries", configYamlFile, len(entries))
	}
}

func TestSaveConfig_SkipsRewriteWhenUnchanged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	viper.Reset()
	t.Cleanup(viper.Reset)

	if err := InitConfig(); err != nil {
		t.Fatalf("InitConfig: %v", err)
	}
	viper.Set("activeenvironment", "prod")
	viper.Set("environments.prod.baseurl", "https://prod.api.identitynow.com")

	if err := SaveConfig(); err != nil {
		t.Fatalf("first SaveConfig: %v", err)
	}

	cfgPath := filepath.Join(home, configFolder, configYamlFile)
	before, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat before: %v", err)
	}

	if err := SaveConfig(); err != nil {
		t.Fatalf("second SaveConfig: %v", err)
	}

	after, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("Stat after: %v", err)
	}
	if !os.SameFile(before, after) {
		t.Fatalf("expected unchanged SaveConfig not to replace config file")
	}
}
