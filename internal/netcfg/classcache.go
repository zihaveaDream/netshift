package netcfg

import (
	"strings"
	"sync"
	"sync/atomic"
)

// The driver class key is what tells a physical adapter from a virtual one,
// and reading it means enumerating every installed adapter's registry entry.
// The entries are therefore cached by adapter GUID: a List that finds every
// adapter's GUID in the cache does not touch the registry at all; a GUID the
// cache has not seen (a device that arrived since, or one the class key does
// not know — that is cached too, as "no entry") reads the key once for all
// adapters; and a manual refresh or a device change drops the cache first,
// so the next List reads it again.
var (
	classMu     sync.Mutex
	classCache  = map[string]AdapterClassInfo{}
	classLoader = adapterClassInfos // reads every entry; a test can stand in
	classReads  atomic.Int64        // registry reads served since the process started
)

// ClassCacheReads is how many times the driver class key has been read since
// the process started: what the cache saved shows as the difference between
// Lists and reads.
func ClassCacheReads() int64 { return classReads.Load() }

// InvalidateClassCache drops the cached driver entries, so the next List
// reads them again. A manual refresh calls it, and so does the change
// watcher when an interface arrives.
func InvalidateClassCache() {
	classMu.Lock()
	classCache = map[string]AdapterClassInfo{}
	classMu.Unlock()
}

// classInfosFor answers the driver entry of every adapter in list, keyed by
// GUID the way List looks it up. Entries in the cache are returned from it;
// one GUID missing reads the key once and merges everything it holds, and a
// GUID the key does not list is cached as no entry, so it is not looked up
// again until the cache is invalidated. The lock is held throughout: a read
// is a matter of milliseconds and Lists are rare, and one read for every
// caller that misses at the same time is the point of the cache.
func classInfosFor(list []Adapter) map[string]AdapterClassInfo {
	keys := make([]string, len(list))
	classMu.Lock()
	defer classMu.Unlock()
	miss := false
	for i := range list {
		keys[i] = strings.ToLower(strings.TrimSpace(list[i].GUID))
		if _, ok := classCache[keys[i]]; !ok {
			miss = true
		}
	}
	if miss {
		for k, v := range classLoader() {
			classCache[k] = v
		}
		classReads.Add(1)
		for _, k := range keys {
			if _, ok := classCache[k]; !ok {
				classCache[k] = AdapterClassInfo{}
			}
		}
	}
	out := make(map[string]AdapterClassInfo, len(list))
	for _, k := range keys {
		out[k] = classCache[k]
	}
	return out
}

// classify applies the cached driver entries to list and sorts it: the part
// of List after the addresses were read, separate so a list read another way
// (a test, a stand-in) is classified exactly as List would.
func classify(list []Adapter) {
	infos := classInfosFor(list)
	for i := range list {
		list[i].ApplyClassification(infos[strings.ToLower(strings.TrimSpace(list[i].GUID))])
	}
	SortAdapters(list)
}
