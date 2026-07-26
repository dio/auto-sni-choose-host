package choosehost

import (
	"testing"
	"unsafe"

	"github.com/envoyproxy/envoy/source/extensions/dynamic_modules/sdk/go/shared"
)

func TestClusterIncrementalSharedAddressHosts(t *testing.T) {
	t.Parallel()

	const address = "127.0.0.1:18443"
	config := parsedConfig{
		headerName:     "x-target-host",
		defaultKey:     "service-a.test",
		incrementalAdd: true,
		hostOrder:      []string{"service-a.test", "service-b.test"},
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
	moduleCluster := (&configFactory{config: config}).Create(handle)

	moduleCluster.OnInit()
	if !handle.preInitComplete {
		t.Fatal("OnInit did not complete cluster pre-initialization")
	}
	if got := len(handle.added); got != 1 {
		t.Fatalf("Init AddHosts calls = %d, want 1", got)
	}
	assertHostSpec(t, handle.added[0], address, "service-a.test")

	moduleCluster.OnServerInitialized()
	if got := len(handle.added); got != 2 {
		t.Fatalf("total AddHosts calls = %d, want 2", got)
	}
	assertHostSpec(t, handle.added[1], address, "service-b.test")

	lb := moduleCluster.NewLoadBalancer()
	serviceA := lb.ChooseHost(testClusterLBContext{
		headers: map[string]string{"x-target-host": "service-a.test"},
	})
	serviceB := lb.ChooseHost(testClusterLBContext{
		headers: map[string]string{"x-target-host": "service-b.test"},
	})
	if serviceA == nil || serviceB == nil {
		t.Fatalf("ChooseHost returned nil: service-a=%p service-b=%p", serviceA, serviceB)
	}
	if serviceA == serviceB {
		t.Fatal("logical hosts sharing an address returned the same host handle")
	}

	fallback := lb.ChooseHost(testClusterLBContext{
		headers: map[string]string{"x-target-host": "unknown.test"},
	})
	if fallback != serviceA {
		t.Fatalf("unknown target returned %p, want default host handle %p", fallback, serviceA)
	}
}

func assertHostSpec(t *testing.T, specs []shared.ClusterHostSpec, address, hostname string) {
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
	added           [][]shared.ClusterHostSpec
	hostStorage     []*byte
	preInitComplete bool
}

func newRecordingClusterHandle() *recordingClusterHandle {
	return &recordingClusterHandle{
		added:       [][]shared.ClusterHostSpec{},
		hostStorage: []*byte{},
	}
}

func (h *recordingClusterHandle) AddHosts(
	specs []shared.ClusterHostSpec,
) ([]shared.ClusterHostHandle, bool) {
	copiedSpecs := append([]shared.ClusterHostSpec{}, specs...)
	h.added = append(h.added, copiedSpecs)

	hosts := make([]shared.ClusterHostHandle, 0, len(specs))
	for range specs {
		storage := new(byte)
		h.hostStorage = append(h.hostStorage, storage)
		hosts = append(hosts, shared.ClusterHostHandle(unsafe.Pointer(storage)))
	}
	return hosts, true
}

func (*recordingClusterHandle) UpdateHostHealth(
	shared.ClusterHostHandle,
	shared.ClusterHostHealth,
) bool {
	return true
}

func (h *recordingClusterHandle) PreInitComplete() {
	h.preInitComplete = true
}

type testClusterLBContext struct {
	headers map[string]string
}

func (c testClusterLBContext) GetDownstreamHeader(
	name string,
) (shared.UnsafeEnvoyBuffer, bool) {
	value, ok := c.headers[name]
	if !ok {
		return shared.UnsafeEnvoyBuffer{}, false
	}
	return shared.UnsafeEnvoyBuffer{
		Ptr: unsafe.StringData(value),
		Len: uint64(len(value)),
	}, true
}
