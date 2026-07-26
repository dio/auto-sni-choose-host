package choosehost

import (
	"testing"
	"unsafe"

	"github.com/dio/transit/up"
)

func TestClusterIncrementalSharedAddressHosts(t *testing.T) {
	t.Parallel()

	const address = "127.0.0.1:18443"
	config := parsedConfig{
		headerName:     "x-target-host",
		defaultKey:     "service-a.test",
		incrementalAdd: true,
		byName: map[string]endpoint{
			"service-a.test": {
				name:     "service-a.test",
				address:  address,
				hostname: "service-a.test",
			},
			"service-b.test": {
				name:     "service-b.test",
				address:  address,
				hostname: "service-b.test",
			},
		},
	}
	handle := newRecordingClusterHandle()
	moduleCluster := (&configFactory{config: config}).NewCluster(handle)

	moduleCluster.Init(handle)
	if !handle.preInitComplete {
		t.Fatal("Init did not complete cluster pre-initialization")
	}
	if got := len(handle.added); got != 1 {
		t.Fatalf("Init AddHosts calls = %d, want 1", got)
	}
	assertHostSpec(t, handle.added[0], address, "service-a.test")

	moduleCluster.ServerInitialized(handle)
	if got := len(handle.added); got != 2 {
		t.Fatalf("total AddHosts calls = %d, want 2", got)
	}
	assertHostSpec(t, handle.added[1], address, "service-b.test")

	lb := moduleCluster.NewClusterLB()
	serviceA, _ := lb.ChooseHost(nil, testClusterLBContext{
		headers: map[string]string{"x-target-host": "service-a.test"},
	})
	serviceB, _ := lb.ChooseHost(nil, testClusterLBContext{
		headers: map[string]string{"x-target-host": "service-b.test"},
	})
	if serviceA == nil || serviceB == nil {
		t.Fatalf("ChooseHost returned nil: service-a=%p service-b=%p", serviceA, serviceB)
	}
	if serviceA == serviceB {
		t.Fatal("logical hosts sharing an address returned the same HostPtr")
	}

	fallback, _ := lb.ChooseHost(nil, testClusterLBContext{
		headers: map[string]string{"x-target-host": "unknown.test"},
	})
	if fallback != serviceA {
		t.Fatalf("unknown target returned %p, want default HostPtr %p", fallback, serviceA)
	}
}

func assertHostSpec(t *testing.T, specs []up.HostSpec, address, hostname string) {
	t.Helper()

	if len(specs) != 1 {
		t.Fatalf("AddHosts specs = %d, want 1", len(specs))
	}
	if specs[0].Address != address {
		t.Errorf("host address = %q, want %q", specs[0].Address, address)
	}
	if specs[0].Hostname != hostname {
		t.Errorf("host hostname = %q, want %q", specs[0].Hostname, hostname)
	}
}

type recordingClusterHandle struct {
	added           [][]up.HostSpec
	hostStorage     []*byte
	preInitComplete bool
}

func newRecordingClusterHandle() *recordingClusterHandle {
	return &recordingClusterHandle{
		added:       [][]up.HostSpec{},
		hostStorage: []*byte{},
	}
}

func (h *recordingClusterHandle) AddHosts(specs []up.HostSpec) []up.HostPtr {
	copiedSpecs := append([]up.HostSpec{}, specs...)
	h.added = append(h.added, copiedSpecs)

	hosts := make([]up.HostPtr, 0, len(specs))
	for range specs {
		storage := new(byte)
		h.hostStorage = append(h.hostStorage, storage)
		hosts = append(hosts, up.HostPtr(unsafe.Pointer(storage)))
	}
	return hosts
}

func (*recordingClusterHandle) RemoveHosts([]up.HostPtr) {}

func (*recordingClusterHandle) UpdateHostHealth(up.HostPtr, up.HostHealth) {}

func (*recordingClusterHandle) FindHostByAddress(string) up.HostPtr {
	return nil
}

func (h *recordingClusterHandle) PreInitComplete() {
	h.preInitComplete = true
}

func (*recordingClusterHandle) Schedule(callback func()) {
	callback()
}

type testClusterLBContext struct {
	up.ClusterLBContext
	headers map[string]string
}

func (c testClusterLBContext) GetHeader(name string) (string, bool) {
	value, ok := c.headers[name]
	return value, ok
}
