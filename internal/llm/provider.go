package llm

import (
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
)

type ProviderConfig struct {
	BaseURL         string
	MaxRetries      *int
	Timeout         time.Duration
	AllowPaidModels bool
}

type ProviderInfo struct {
	DefaultBaseURL string
	EnvKey         string
	ExtraEnv       []string
	KeyOptional    bool
	Free           bool
	LegacyV1       bool
}

func RegisterProviderInfo(name string, info ProviderInfo) {
	providersMu.Lock()
	defer providersMu.Unlock()
	if name == "" {
		panic("llm: RegisterProviderInfo needs a name")
	}
	infos[name] = info
}

func LookupProviderInfo(name string) (ProviderInfo, bool) {
	providersMu.RLock()
	defer providersMu.RUnlock()
	i, ok := infos[name]
	return i, ok
}

type ProviderFactory func(ProviderConfig) (Client, error)

var (
	providersMu sync.RWMutex
	providers   = map[string]ProviderFactory{}
	infos       = map[string]ProviderInfo{}
)

func RegisterProvider(name string, f ProviderFactory) {
	providersMu.Lock()
	defer providersMu.Unlock()
	if name == "" || f == nil {
		panic("llm: RegisterProvider needs a name and a factory")
	}
	if _, dup := providers[name]; dup {
		panic("llm: provider " + name + " registered twice")
	}
	providers[name] = f
}

func Providers() []string {
	providersMu.RLock()
	defer providersMu.RUnlock()
	return slices.Sorted(maps.Keys(providers))
}

func NewProvider(name string, cfg ProviderConfig) (Client, error) {
	providersMu.RLock()
	f, ok := providers[name]
	providersMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("llm: unknown provider %q (registered: %v; did you import its package?)", name, Providers())
	}
	return f(cfg)
}
