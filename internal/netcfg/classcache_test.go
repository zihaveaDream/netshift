package netcfg

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// classLoaderFake stands in for the registry read: it counts its calls and
// answers the entries of the fake driver class key.
type classLoaderFake struct {
	entries map[string]AdapterClassInfo
	calls   atomic.Int32
	fail    bool
}

func (f *classLoaderFake) load() map[string]AdapterClassInfo {
	f.calls.Add(1)
	if f.fail {
		return nil
	}
	return f.entries
}

// swapClassLoader makes the cache read through fake and drops whatever was
// cached before; the restore function puts the previous loader and cache
// back.
func swapClassLoader(fake *classLoaderFake) (restore func()) {
	classMu.Lock()
	oldLoader, oldCache := classLoader, classCache
	classLoader = fake.load
	classCache = map[string]AdapterClassInfo{}
	classMu.Unlock()
	return func() {
		classMu.Lock()
		classLoader, classCache = oldLoader, oldCache
		classMu.Unlock()
	}
}

func installClassLoader(t *testing.T, fake *classLoaderFake) {
	t.Helper()
	t.Cleanup(swapClassLoader(fake))
}

func physicalEntry(id string) AdapterClassInfo {
	return AdapterClassInfo{HasCharacteristics: true, Characteristics: ncfPhysical, ComponentID: "PCI\\VEN_8086"}
}

func categoryOf(list []Adapter, name string) AdapterCategory {
	for _, ad := range list {
		if ad.Name == name {
			return ad.Category
		}
	}
	return CategoryEthernet
}

// TestClassCacheHitsAfterFirstRead: the first classification reads the
// driver key once for every adapter; the same adapters again do not read it
// at all, and a new adapter among them reads it once more, for all.
func TestClassCacheHitsAfterFirstRead(t *testing.T) {
	fake := &classLoaderFake{entries: map[string]AdapterClassInfo{
		"eth-1": physicalEntry("PCI"),
		"vm-1":  {HasCharacteristics: true, Characteristics: ncfVirtual, ComponentID: "*VMnetAdapter8"},
	}}
	installClassLoader(t, fake)
	list := []Adapter{
		{Name: "以太网", GUID: "{ETH-1}", IfType: 6},
		{Name: "VMware Network Adapter VMnet8", GUID: "vm-1", IfType: 6},
	}
	classify(list)
	if fake.calls.Load() != 1 || categoryOf(list, "以太网") != CategoryEthernet || categoryOf(list, "VMware Network Adapter VMnet8") != CategoryVirtual {
		t.Fatalf("reads %d, categories %v", fake.calls.Load(), list)
	}
	if list[0].Name != "以太网" || !list[1].VirtualOrVPN {
		t.Fatalf("order %v", list)
	}
	// Cached: sorted the same way, nothing read.
	list = []Adapter{
		{Name: "VMware Network Adapter VMnet8", GUID: "vm-1", IfType: 6},
		{Name: "以太网", GUID: "ETH-1", IfType: 6},
	}
	classify(list)
	if fake.calls.Load() != 1 || list[0].Name != "以太网" || !list[1].VirtualOrVPN {
		t.Fatalf("cached: reads %d, list %+v", fake.calls.Load(), list)
	}
	// A device that arrived: its GUID is not cached, so the key is read once
	// more and every adapter is classified again from the fresh entries.
	list = append(list, Adapter{Name: "WLAN", GUID: "wl-1", IfType: ifTypeIEEE80211})
	fake.entries["wl-1"] = AdapterClassInfo{HasCharacteristics: true, Characteristics: ncfPhysical, ComponentID: "PCI\\VEN_8086&DEV_24FD"}
	classify(list)
	if fake.calls.Load() != 2 || categoryOf(list, "WLAN") != CategoryWiFi || categoryOf(list, "以太网") != CategoryEthernet {
		t.Fatalf("after arrival: reads %d, list %+v", fake.calls.Load(), list)
	}
	if list[0].Name != "WLAN" {
		t.Errorf("Wi-Fi should sort before Ethernet among physical adapters: %v", list)
	}
	// A GUID the key does not know is cached as "no entry": it is not read
	// again on the next List.
	list = append(list, Adapter{Name: "WAN Miniport", GUID: "unknown-1", IfType: ifTypePPP})
	classify(list)
	reads := fake.calls.Load()
	classify(list)
	if reads != 3 || fake.calls.Load() != reads {
		t.Fatalf("unknown GUID: reads %d then %d, want 3 then 3", reads, fake.calls.Load())
	}
	if categoryOf(list, "WAN Miniport") != CategoryVPN {
		t.Errorf("a PPP interface without a driver entry classifies by IfType: %v", categoryOf(list, "WAN Miniport"))
	}
}

// TestClassCacheInvalidationRereads: InvalidateClassCache makes the next
// classification read the key again, which is what a manual refresh and a
// device change want; without it a changed entry stays cached.
func TestClassCacheInvalidationRereads(t *testing.T) {
	fake := &classLoaderFake{entries: map[string]AdapterClassInfo{"eth-1": physicalEntry("PCI")}}
	installClassLoader(t, fake)
	list := []Adapter{{Name: "以太网", GUID: "ETH-1", IfType: 6}}
	classify(list)
	classify(list)
	if fake.calls.Load() != 1 || list[0].Category != CategoryEthernet {
		t.Fatalf("precondition: reads %d, %v", fake.calls.Load(), list[0].Category)
	}
	// The driver entry changes underneath (a driver reinstalled) while the
	// cache is kept: the stale entry is what classifies.
	fake.entries["eth-1"] = AdapterClassInfo{HasCharacteristics: true, Characteristics: ncfVirtual, ComponentID: "root\\virtual"}
	classify(list)
	if fake.calls.Load() != 1 || list[0].Category != CategoryEthernet {
		t.Fatalf("stale cache: reads %d, %v", fake.calls.Load(), list[0].Category)
	}
	InvalidateClassCache()
	classify(list)
	if fake.calls.Load() != 2 || list[0].Category != CategoryVirtual {
		t.Fatalf("after invalidation: reads %d, %v", fake.calls.Load(), list[0].Category)
	}
}

// TestClassCacheReadFailureIsCachedAndRetried: a key that cannot be read
// classifies by IfType alone for that List, is not read again until the
// cache is invalidated, and reads fine after that.
func TestClassCacheReadFailureIsCachedAndRetried(t *testing.T) {
	fake := &classLoaderFake{fail: true}
	installClassLoader(t, fake)
	before := ClassCacheReads()
	list := []Adapter{{Name: "以太网", GUID: "ETH-1", IfType: 6}}
	classify(list)
	if fake.calls.Load() != 1 || list[0].Category != CategoryEthernet || ClassCacheReads()-before != 1 {
		t.Fatalf("failed read: reads %d, category %v, counter %d", fake.calls.Load(), list[0].Category, ClassCacheReads()-before)
	}
	classify(list)
	if fake.calls.Load() != 1 {
		t.Fatalf("the failed read was repeated without invalidation: %d", fake.calls.Load())
	}
	InvalidateClassCache()
	fake.fail = false
	fake.entries = map[string]AdapterClassInfo{"eth-1": {HasCharacteristics: true, Characteristics: ncfVirtual, ComponentID: "x"}}
	classify(list)
	if fake.calls.Load() != 2 || list[0].Category != CategoryVirtual {
		t.Fatalf("after retry: reads %d, %v", fake.calls.Load(), list[0].Category)
	}
}

// TestClassCacheConcurrentListsReadOnce: callers that miss at the same time
// get one read between them.
func TestClassCacheConcurrentListsReadOnce(t *testing.T) {
	fake := &classLoaderFake{entries: map[string]AdapterClassInfo{"eth-1": physicalEntry("PCI")}}
	installClassLoader(t, fake)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			classify([]Adapter{{Name: "以太网", GUID: "ETH-1", IfType: 6}})
		}()
	}
	wg.Wait()
	if fake.calls.Load() != 1 {
		t.Errorf("16 concurrent first classifications read the key %d times", fake.calls.Load())
	}
}

// BenchmarkAdapterClassificationCached measures what a List pays for the
// classification once the driver entries are cached: the GUID lookup and
// ClassifyAdapter for 32 adapters (the AdapterFiltering input) with no
// registry read. Comparable to BenchmarkAdapterClassification (one adapter,
// classification alone) and BenchmarkAdapterFiltering (32 adapters).
func BenchmarkAdapterClassificationCached(b *testing.B) {
	fake := &classLoaderFake{entries: map[string]AdapterClassInfo{}}
	restore := swapClassLoader(fake)
	defer restore()
	list := make([]Adapter, 32)
	for i := range list {
		guid := strings.ToLower("{ETH-" + strconv.Itoa(i) + "}")
		list[i] = Adapter{Name: "以太网 " + strconv.Itoa(i), Description: "PCIe Gigabit Ethernet", GUID: guid, IfType: 6, Index: i + 1}
		fake.entries[guid] = physicalEntry("PCI")
	}
	classify(list)
	reads := fake.calls.Load()
	b.ReportAllocs()
	for b.Loop() {
		classify(list)
	}
	if fake.calls.Load() != reads {
		b.Fatal("the cached classification read the driver key")
	}
}

// BenchmarkAdapterListLive measures the machine's own List — a read-only
// query, like TestLiveAdapters — with the driver entries read from the
// registry (uncached) and with them cached (cached). It runs only with
// NETSHIFT_LIVE=1, so the usual run never touches the machine.
func BenchmarkAdapterListLive(b *testing.B) {
	if os.Getenv("NETSHIFT_LIVE") != "1" {
		b.Skip("set NETSHIFT_LIVE=1 to read this machine's adapters")
	}
	b.Run("uncached", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			InvalidateClassCache()
			if _, err := List(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cached", func(b *testing.B) {
		if _, err := List(); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := List(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
