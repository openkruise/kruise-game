/*
Copyright 2024 The Kruise Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package alibabacloud

import (
	"context"
	"encoding/json"
	gamekruiseiov1alpha1 "github.com/openkruise/kruise-game/apis/v1alpha1"
	"github.com/openkruise/kruise-game/pkg/util"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"os"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sync"
	"testing"
)

func TestMultiNLBRebuildsServiceWithCurrentProtocol(t *testing.T) {
	oldConf := []gamekruiseiov1alpha1.NetworkConfParams{
		{Name: NlbIdNamesConfigName, Value: "nlb-a/a"},
		{Name: PortProtocolsConfigName, Value: "8601/UDP"},
		{Name: FixedConfigName, Value: "true"},
	}
	newConf := append([]gamekruiseiov1alpha1.NetworkConfParams(nil), oldConf...)
	newConf[1].Value = "8601/TCPUDP"
	newConfBytes, err := json.Marshal(newConf)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{
		Name: "game-0", Namespace: "default", UID: "new-pod",
		Annotations: map[string]string{
			gamekruiseiov1alpha1.GameServerNetworkType:   MultiNlbsNetwork,
			gamekruiseiov1alpha1.GameServerNetworkConf:   string(newConfBytes),
			gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`,
		},
	}}
	oldParsed, err := parseMultiNLBsConfig(oldConf)
	if err != nil {
		t.Fatal(err)
	}
	oldService := &corev1.Service{ObjectMeta: metav1.ObjectMeta{
		Name: "game-0-a", Namespace: "default",
		Annotations:     map[string]string{SlbConfigHashKey: util.GetHash(oldParsed)},
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "game.kruise.io/v1alpha1", Kind: "GameServerSet", Name: "game", UID: "existing-gss"}},
	}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 1051, TargetPort: intstr.FromInt(8601), Protocol: corev1.ProtocolUDP}}}}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	// GSS 不在客户端中，构造 Service 时会回退到 Pod owner；更新必须保留原归属。
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(oldService).Build()
	plugin := &MultiNlbsPlugin{minPort: 1051, maxPort: 1052, cache: [][]bool{{true, false}}, podAllocate: map[string]*lbsPorts{
		"default/game-0": {index: 0, lbIds: []string{"nlb-a"}, ports: []int32{1051}, targetPort: []int{8601}, protocols: []corev1.Protocol{corev1.ProtocolUDP}},
	}}
	if _, err := plugin.OnPodUpdated(c, pod, context.Background()); err != nil {
		t.Fatal(err)
	}
	updated := &corev1.Service{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: oldService.Name, Namespace: oldService.Namespace}, updated); err != nil {
		t.Fatal(err)
	}
	if len(updated.Spec.Ports) != 2 || updated.Spec.Ports[0].Port != 1051 || updated.Spec.Ports[1].Port != 1051 || updated.Spec.Ports[0].Protocol != corev1.ProtocolTCP || updated.Spec.Ports[1].Protocol != corev1.ProtocolUDP {
		t.Fatalf("Service still uses old protocol: %+v", updated.Spec.Ports)
	}
	if !reflect.DeepEqual(updated.OwnerReferences, oldService.OwnerReferences) {
		t.Fatal("protocol update changed existing Service ownership")
	}
	newParsed, err := parseMultiNLBsConfig(newConf)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Annotations[SlbConfigHashKey] != util.GetHash(newParsed) {
		t.Fatal("Service configuration hash was not refreshed")
	}
}

func TestMultiNLBNewServiceUsesCurrentProtocolWithOldAllocation(t *testing.T) {
	conf := []gamekruiseiov1alpha1.NetworkConfParams{
		{Name: NlbIdNamesConfigName, Value: "nlb-a/a"},
		{Name: PortProtocolsConfigName, Value: "8601/TCPUDP"},
		{Name: FixedConfigName, Value: "true"},
	}
	configBytes, err := json.Marshal(conf)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{
		Name: "game-0", Namespace: "default", UID: "new-pod",
		Annotations: map[string]string{
			gamekruiseiov1alpha1.GameServerNetworkType:   MultiNlbsNetwork,
			gamekruiseiov1alpha1.GameServerNetworkConf:   string(configBytes),
			gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`,
		},
	}}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	plugin := &MultiNlbsPlugin{minPort: 1051, maxPort: 1052, cache: [][]bool{{true, false}}, podAllocate: map[string]*lbsPorts{
		"default/game-0": {index: 0, lbIds: []string{"nlb-a"}, ports: []int32{1051}, targetPort: []int{8601}, protocols: []corev1.Protocol{corev1.ProtocolUDP}},
	}}
	if _, err := plugin.OnPodUpdated(c, pod, context.Background()); err != nil {
		t.Fatal(err)
	}
	created := &corev1.Service{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: "game-0-a", Namespace: "default"}, created); err != nil {
		t.Fatal(err)
	}
	if len(created.Spec.Ports) != 2 || created.Spec.Ports[0].Port != 1051 || created.Spec.Ports[1].Port != 1051 || created.Spec.Ports[0].Protocol != corev1.ProtocolTCP || created.Spec.Ports[1].Protocol != corev1.ProtocolUDP {
		t.Fatalf("new Service reused old protocol: %+v", created.Spec.Ports)
	}
}

func TestInitMultiLBCacheRecoversTCPUDPAsOneAllocatedPort(t *testing.T) {
	svc := corev1.Service{ObjectMeta: metav1.ObjectMeta{
		Namespace: "default", Name: "game-0-a",
		Annotations: map[string]string{LBIDBelongIndexKey: "0"},
		Labels:      map[string]string{SlbIdLabelKey: "nlb-a"},
	}, Spec: corev1.ServiceSpec{
		Selector: map[string]string{SvcSelectorKey: "game-0"},
		Ports: []corev1.ServicePort{
			{Port: 1051, TargetPort: intstr.FromInt(8601), Protocol: corev1.ProtocolTCP},
			{Port: 1051, TargetPort: intstr.FromInt(8601), Protocol: corev1.ProtocolUDP},
		},
	}}
	allocations, cache := initMultiLBCache([]corev1.Service{svc}, 1052, 1051, nil)
	allocated := allocations["default/game-0"]
	if allocated == nil || !reflect.DeepEqual(allocated.ports, []int32{1051}) || !reflect.DeepEqual(allocated.protocols, []corev1.Protocol{ProtocolTCPUDP}) || !cache[0][0] {
		t.Fatalf("incorrect recovered allocation: %+v, cache: %v", allocated, cache)
	}
}

func TestParseMultiNLBsConfig(t *testing.T) {
	tests := []struct {
		conf            []gamekruiseiov1alpha1.NetworkConfParams
		multiNLBsConfig *multiNLBsConfig
	}{
		// case 0
		{
			conf: []gamekruiseiov1alpha1.NetworkConfParams{
				{
					Name:  NlbIdNamesConfigName,
					Value: "id-xx-A/dianxin,id-xx-B/liantong,id-xx-C/dianxin,id-xx-D/liantong",
				},
				{
					Name:  PortProtocolsConfigName,
					Value: "80/TCP,80/UDP",
				},
			},
			multiNLBsConfig: &multiNLBsConfig{
				lbNames: map[string]string{
					"id-xx-A": "dianxin",
					"id-xx-B": "liantong",
					"id-xx-C": "dianxin",
					"id-xx-D": "liantong",
				},
				idList: [][]string{
					{
						"id-xx-A", "id-xx-B",
					},
					{
						"id-xx-C", "id-xx-D",
					},
				},
			},
		},
		// case 1
		{
			conf: []gamekruiseiov1alpha1.NetworkConfParams{
				{
					Name:  NlbIdNamesConfigName,
					Value: "id-xx-A/dianxin,id-xx-B/dianxin,id-xx-C/dianxin,id-xx-D/liantong,id-xx-E/liantong,id-xx-F/liantong",
				},
				{
					Name:  PortProtocolsConfigName,
					Value: "80/TCP,80/UDP",
				},
			},
			multiNLBsConfig: &multiNLBsConfig{
				lbNames: map[string]string{
					"id-xx-A": "dianxin",
					"id-xx-B": "dianxin",
					"id-xx-C": "dianxin",
					"id-xx-D": "liantong",
					"id-xx-E": "liantong",
					"id-xx-F": "liantong",
				},
				idList: [][]string{
					{
						"id-xx-A", "id-xx-D",
					},
					{
						"id-xx-B", "id-xx-E",
					},
					{
						"id-xx-C", "id-xx-F",
					},
				},
			},
		},
	}

	for i, tt := range tests {
		actual, err := parseMultiNLBsConfig(tt.conf)
		if err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(actual.lbNames, tt.multiNLBsConfig.lbNames) {
			t.Errorf("case %d: parseMultiNLBsConfig lbNames actual: %v, expect: %v", i, actual.lbNames, tt.multiNLBsConfig.lbNames)
		}
		if !reflect.DeepEqual(actual.idList, tt.multiNLBsConfig.idList) {
			t.Errorf("case %d: parseMultiNLBsConfig idList actual: %v, expect: %v", i, actual.idList, tt.multiNLBsConfig.idList)
		}
	}
}

func TestAllocate(t *testing.T) {
	tests := []struct {
		plugin           *MultiNlbsPlugin
		conf             *multiNLBsConfig
		nsName           string
		lbsPorts         *lbsPorts
		cacheAfter       [][]bool
		podAllocateAfter map[string]*lbsPorts
	}{
		// case 0: cache is nil
		{
			plugin: &MultiNlbsPlugin{
				maxPort:     int32(8002),
				minPort:     int32(8000),
				blockPorts:  []int32{8001},
				mutex:       sync.RWMutex{},
				podAllocate: make(map[string]*lbsPorts),
				cache:       make([][]bool, 0),
			},
			conf: &multiNLBsConfig{
				lbNames: map[string]string{
					"id-xx-A": "dianxin",
					"id-xx-B": "liantong",
					"id-xx-C": "dianxin",
					"id-xx-D": "liantong",
				},
				idList: [][]string{
					{
						"id-xx-A", "id-xx-B",
					},
					{
						"id-xx-C", "id-xx-D",
					},
				},
				targetPorts:    []int{80, 80},
				protocols:      []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
				allocatePolicy: "default",
			},
			nsName: "default/test-0",
			lbsPorts: &lbsPorts{
				index:      0,
				lbIds:      []string{"id-xx-A", "id-xx-B"},
				ports:      []int32{8000, 8002},
				targetPort: []int{80, 80},
				protocols:  []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
			},
			cacheAfter: [][]bool{{true, true, true}, {false, true, false}},
			podAllocateAfter: map[string]*lbsPorts{
				"default/test-0": {
					index:      0,
					lbIds:      []string{"id-xx-A", "id-xx-B"},
					ports:      []int32{8000, 8002},
					targetPort: []int{80, 80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
				},
			},
		},
		// case 1: cache not nil & new pod
		{
			plugin: &MultiNlbsPlugin{
				maxPort:    int32(8002),
				minPort:    int32(8000),
				blockPorts: []int32{8001},
				mutex:      sync.RWMutex{},
				podAllocate: map[string]*lbsPorts{
					"default/test-0": {
						index:      0,
						lbIds:      []string{"id-xx-A", "id-xx-B"},
						ports:      []int32{8000},
						targetPort: []int{80},
						protocols:  []corev1.Protocol{corev1.ProtocolTCP},
					},
				},
				cache: [][]bool{{true, true, false}},
			},
			conf: &multiNLBsConfig{
				lbNames: map[string]string{
					"id-xx-A": "dianxin",
					"id-xx-B": "liantong",
					"id-xx-C": "dianxin",
					"id-xx-D": "liantong",
				},
				idList: [][]string{
					{
						"id-xx-A", "id-xx-B",
					},
					{
						"id-xx-C", "id-xx-D",
					},
				},
				targetPorts:    []int{80, 80},
				protocols:      []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
				allocatePolicy: "default",
			},
			nsName: "default/test-1",
			lbsPorts: &lbsPorts{
				index:      1,
				lbIds:      []string{"id-xx-C", "id-xx-D"},
				ports:      []int32{8000, 8002},
				targetPort: []int{80, 80},
				protocols:  []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
			},
			cacheAfter: [][]bool{{true, true, false}, {true, true, true}},
			podAllocateAfter: map[string]*lbsPorts{
				"default/test-0": {
					index:      0,
					lbIds:      []string{"id-xx-A", "id-xx-B"},
					ports:      []int32{8000},
					targetPort: []int{80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP},
				},
				"default/test-1": {
					index:      1,
					lbIds:      []string{"id-xx-C", "id-xx-D"},
					ports:      []int32{8000, 8002},
					targetPort: []int{80, 80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
				},
			},
		},
		// case 2: cache not nil & old pod
		{
			plugin: &MultiNlbsPlugin{
				maxPort:    int32(8002),
				minPort:    int32(8000),
				blockPorts: []int32{8001},
				mutex:      sync.RWMutex{},
				podAllocate: map[string]*lbsPorts{
					"default/test-0": {
						index:      0,
						lbIds:      []string{"id-xx-A", "id-xx-B"},
						ports:      []int32{8000},
						targetPort: []int{80},
						protocols:  []corev1.Protocol{corev1.ProtocolTCP},
					},
				},
				cache: [][]bool{{true, true, false}},
			},
			conf: &multiNLBsConfig{
				lbNames: map[string]string{
					"id-xx-A": "dianxin",
					"id-xx-B": "liantong",
					"id-xx-C": "dianxin",
					"id-xx-D": "liantong",
				},
				idList: [][]string{
					{
						"id-xx-A", "id-xx-B",
					},
					{
						"id-xx-C", "id-xx-D",
					},
				},
				targetPorts:    []int{80},
				protocols:      []corev1.Protocol{corev1.ProtocolTCP},
				allocatePolicy: "default",
			},
			nsName: "default/test-0",
			lbsPorts: &lbsPorts{
				index:      0,
				lbIds:      []string{"id-xx-A", "id-xx-B"},
				ports:      []int32{8000},
				targetPort: []int{80},
				protocols:  []corev1.Protocol{corev1.ProtocolTCP},
			},
			cacheAfter: [][]bool{{true, true, false}},
			podAllocateAfter: map[string]*lbsPorts{
				"default/test-0": {
					index:      0,
					lbIds:      []string{"id-xx-A", "id-xx-B"},
					ports:      []int32{8000},
					targetPort: []int{80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP},
				},
			},
		},
		// case 3: balanced allocatePolicy
		{
			plugin: &MultiNlbsPlugin{
				maxPort: int32(8001),
				minPort: int32(8000),
				mutex:   sync.RWMutex{},
				podAllocate: map[string]*lbsPorts{
					"default/test-0": {
						index:      0,
						lbIds:      []string{"id-xx-A", "id-xx-B"},
						ports:      []int32{8000},
						targetPort: []int{80},
						protocols:  []corev1.Protocol{corev1.ProtocolTCP},
					},
				},
				cache: [][]bool{{true, false}},
			},
			conf: &multiNLBsConfig{
				lbNames: map[string]string{
					"id-xx-A": "dianxin",
					"id-xx-B": "liantong",
					"id-xx-C": "dianxin",
					"id-xx-D": "liantong",
				},
				idList: [][]string{
					{
						"id-xx-A", "id-xx-B",
					},
					{
						"id-xx-C", "id-xx-D",
					},
				},
				targetPorts:    []int{80},
				protocols:      []corev1.Protocol{corev1.ProtocolTCP},
				allocatePolicy: "balanced",
			},
			nsName: "default/test-1",
			lbsPorts: &lbsPorts{
				index:      1,
				lbIds:      []string{"id-xx-C", "id-xx-D"},
				ports:      []int32{8000},
				targetPort: []int{80},
				protocols:  []corev1.Protocol{corev1.ProtocolTCP},
			},
			cacheAfter: [][]bool{{true, false}, {true, false}},
			podAllocateAfter: map[string]*lbsPorts{
				"default/test-0": {
					index:      0,
					lbIds:      []string{"id-xx-A", "id-xx-B"},
					ports:      []int32{8000},
					targetPort: []int{80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP},
				},
				"default/test-1": {
					index:      1,
					lbIds:      []string{"id-xx-C", "id-xx-D"},
					ports:      []int32{8000},
					targetPort: []int{80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP},
				},
			},
		},
	}

	for i, tt := range tests {
		plugin := tt.plugin
		lbsPorts, err := plugin.allocate(tt.conf, tt.nsName)
		if err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(lbsPorts, tt.lbsPorts) {
			t.Errorf("case %d: allocate actual: %v, expect: %v", i, lbsPorts, tt.lbsPorts)
		}
		if !reflect.DeepEqual(plugin.podAllocate, tt.podAllocateAfter) {
			t.Errorf("case %d: podAllocate actual: %v, expect: %v", i, plugin.podAllocate, tt.podAllocateAfter)
		}
		if !reflect.DeepEqual(plugin.cache, tt.cacheAfter) {
			t.Errorf("case %d: cache actual: %v, expect: %v", i, plugin.cache, tt.cacheAfter)
		}
	}
}

func TestAllocateRefreshesCachedProtocolWithoutChangingFrontendPort(t *testing.T) {
	plugin := &MultiNlbsPlugin{
		minPort: 8000, maxPort: 8001,
		podAllocate: map[string]*lbsPorts{
			"default/test-0": {
				index: 0, lbIds: []string{"nlb-a"}, ports: []int32{8000},
				targetPort: []int{8601}, protocols: []corev1.Protocol{corev1.ProtocolUDP},
			},
		},
		cache: [][]bool{{true, false}},
	}
	conf := &multiNLBsConfig{
		idList: [][]string{{"nlb-a"}}, lbNames: map[string]string{"nlb-a": "a"},
		targetPorts: []int{8661}, protocols: []corev1.Protocol{ProtocolTCPUDP},
	}
	allocated, err := plugin.allocate(conf, "default/test-0")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(allocated.ports, []int32{8000}) || !reflect.DeepEqual(allocated.targetPort, conf.targetPorts) || !reflect.DeepEqual(allocated.protocols, conf.protocols) {
		t.Fatalf("cached allocation did not retain frontend port and refresh service configuration: %+v", allocated)
	}
	if !plugin.cache[0][0] || plugin.cache[0][1] {
		t.Fatalf("refresh changed allocated frontend ports: %v", plugin.cache)
	}
	conf.targetPorts[0] = 9999
	if allocated.targetPort[0] != 8661 {
		t.Fatal("cached allocation aliases mutable configuration")
	}
}

func TestAllocateRejectsDifferentPortCountForExistingAllocation(t *testing.T) {
	plugin := &MultiNlbsPlugin{
		minPort: 8000, maxPort: 8001,
		podAllocate: map[string]*lbsPorts{"default/test-0": {
			index: 0, ports: []int32{8000}, targetPort: []int{8601}, protocols: []corev1.Protocol{corev1.ProtocolUDP},
		}},
		cache: [][]bool{{true, false}},
	}
	_, err := plugin.allocate(&multiNLBsConfig{targetPorts: []int{8601, 8602}, protocols: []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP}}, "default/test-0")
	if err == nil {
		t.Fatal("expected a port-count mismatch error")
	}
	if len(plugin.podAllocate["default/test-0"].ports) != 1 || !plugin.cache[0][0] {
		t.Fatal("rejected configuration changed the existing allocation")
	}
}

func TestDeAllocate(t *testing.T) {
	tests := []struct {
		plugin           *MultiNlbsPlugin
		nsName           string
		cacheAfter       [][]bool
		podAllocateAfter map[string]*lbsPorts
	}{
		{
			plugin: &MultiNlbsPlugin{
				maxPort:    int32(8002),
				minPort:    int32(8000),
				blockPorts: []int32{8001},
				mutex:      sync.RWMutex{},
				podAllocate: map[string]*lbsPorts{
					"default/test-0": {
						index:      0,
						lbIds:      []string{"id-xx-A", "id-xx-B"},
						ports:      []int32{8000},
						targetPort: []int{80},
						protocols:  []corev1.Protocol{corev1.ProtocolTCP},
					},
					"default/test-1": {
						index:      1,
						lbIds:      []string{"id-xx-C", "id-xx-D"},
						ports:      []int32{8000, 8002},
						targetPort: []int{80, 80},
						protocols:  []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP},
					},
				},
				cache: [][]bool{{true, true, false}, {true, true, true}},
			},
			nsName:     "default/test-1",
			cacheAfter: [][]bool{{true, true, false}, {false, true, false}},
			podAllocateAfter: map[string]*lbsPorts{
				"default/test-0": {
					index:      0,
					lbIds:      []string{"id-xx-A", "id-xx-B"},
					ports:      []int32{8000},
					targetPort: []int{80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP},
				},
			},
		},
	}

	for i, tt := range tests {
		plugin := tt.plugin
		plugin.deAllocate(tt.nsName)

		if !reflect.DeepEqual(plugin.podAllocate, tt.podAllocateAfter) {
			t.Errorf("case %d: podAllocate actual: %v, expect: %v", i, plugin.podAllocate, tt.podAllocateAfter)
		}
		if !reflect.DeepEqual(plugin.cache, tt.cacheAfter) {
			t.Errorf("case %d: cache actual: %v, expect: %v", i, plugin.cache, tt.cacheAfter)
		}
	}
}

func TestInitMultiLBCache(t *testing.T) {
	tests := []struct {
		svcList     []corev1.Service
		maxPort     int32
		minPort     int32
		blockPorts  []int32
		podAllocate map[string]*lbsPorts
		cache       [][]bool
	}{
		{
			svcList: []corev1.Service{
				{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							LBIDBelongIndexKey: "0",
						},
						Labels: map[string]string{
							SlbIdLabelKey:               "xxx-A",
							ServiceBelongNetworkTypeKey: MultiNlbsNetwork,
						},
						Namespace: "ns-0",
						Name:      "name-0",
					},
					Spec: corev1.ServiceSpec{
						Type: corev1.ServiceTypeLoadBalancer,
						Selector: map[string]string{
							SvcSelectorKey: "pod-A",
						},
						Ports: []corev1.ServicePort{
							{
								TargetPort: intstr.FromInt(80),
								Port:       666,
								Protocol:   corev1.ProtocolTCP,
							},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							LBIDBelongIndexKey: "0",
						},
						Labels: map[string]string{
							SlbIdLabelKey:               "xxx-B",
							ServiceBelongNetworkTypeKey: MultiNlbsNetwork,
						},
						Namespace: "ns-0",
						Name:      "name-1",
					},
					Spec: corev1.ServiceSpec{
						Type: corev1.ServiceTypeLoadBalancer,
						Selector: map[string]string{
							SvcSelectorKey: "pod-A",
						},
						Ports: []corev1.ServicePort{
							{
								TargetPort: intstr.FromInt(80),
								Port:       666,
								Protocol:   corev1.ProtocolTCP,
							},
						},
					},
				},
			},
			maxPort:    int32(667),
			minPort:    int32(665),
			blockPorts: []int32{},
			podAllocate: map[string]*lbsPorts{
				"ns-0/pod-A": {
					index:      0,
					lbIds:      []string{"xxx-A", "xxx-B"},
					ports:      []int32{666},
					targetPort: []int{80},
					protocols:  []corev1.Protocol{corev1.ProtocolTCP},
				},
			},
			cache: [][]bool{{false, true, false}},
		},
	}
	for i, tt := range tests {
		podAllocate, cache := initMultiLBCache(tt.svcList, tt.maxPort, tt.minPort, tt.blockPorts)

		if !reflect.DeepEqual(podAllocate, tt.podAllocate) {
			t.Errorf("case %d: podAllocate actual: %v, expect: %v", i, podAllocate, tt.podAllocate)
		}
		if !reflect.DeepEqual(cache, tt.cache) {
			t.Errorf("case %d: cache actual: %v, expect: %v", i, cache, tt.cache)
		}
	}
}

func TestMultiNLBTrafficPolicyAPIUpdates(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run API Server validation")
	}
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	})
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conf := []gamekruiseiov1alpha1.NetworkConfParams{{Name: NlbIdNamesConfigName, Value: "nlb-a/a"}, {Name: PortProtocolsConfigName, Value: "8080/TCP"}, {Name: ExternalTrafficPolicyTypeConfigName, Value: "Local"}}
	data, _ := json.Marshal(conf)
	pod := &corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{Name: "game-0", Namespace: "default", UID: "test-pod", Annotations: map[string]string{gamekruiseiov1alpha1.GameServerNetworkType: MultiNlbsNetwork, gamekruiseiov1alpha1.GameServerNetworkConf: string(data), gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`}}}
	plugin := &MultiNlbsPlugin{minPort: 1000, maxPort: 1002, cache: [][]bool{}, podAllocate: map[string]*lbsPorts{}}
	if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
		t.Fatal(err)
	}
	key := client.ObjectKey{Namespace: "default", Name: "game-0-a"}
	svc := &corev1.Service{}
	if err := c.Get(ctx, key, svc); err != nil {
		t.Fatal(err)
	}
	uid, ip, port := svc.UID, svc.Spec.ClusterIP, svc.Spec.Ports[0].Port
	if svc.Spec.HealthCheckNodePort == 0 {
		t.Fatal("Local service has no health check port")
	}
	// 模拟 Fixed Service 原有的 GSS 归属，验证策略更新不会重写它。
	owners := []metav1.OwnerReference{{APIVersion: "game.kruise.io/v1alpha1", Kind: "GameServerSet", Name: "game", UID: "existing-gss"}}
	svc.OwnerReferences = owners
	svc.Annotations["test/keep"] = "yes"
	if err := c.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"Cluster", "Local"} {
		t.Run(policy, func(t *testing.T) {
			conf[2].Value = policy
			data, _ = json.Marshal(conf)
			pod.Annotations[gamekruiseiov1alpha1.GameServerNetworkConf] = string(data)
			if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, key, svc); err != nil {
				t.Fatal(err)
			}
			if string(svc.Spec.ExternalTrafficPolicy) != policy {
				t.Fatalf("policy not applied: %s", svc.Spec.ExternalTrafficPolicy)
			}
			if (svc.Spec.HealthCheckNodePort == 0) != (policy == "Cluster") {
				t.Fatalf("invalid health check port: %d", svc.Spec.HealthCheckNodePort)
			}
			if svc.UID != uid || svc.Spec.ClusterIP != ip || svc.Spec.Ports[0].Port != port || svc.Annotations["test/keep"] != "yes" {
				t.Fatal("unrelated service fields changed")
			}
			if !reflect.DeepEqual(svc.OwnerReferences, owners) {
				t.Fatal("traffic policy update changed existing Service ownership")
			}
			rv := svc.ResourceVersion
			if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, key, svc); err != nil {
				t.Fatal(err)
			}
			if svc.ResourceVersion != rv {
				t.Fatal("unchanged config updated Service again")
			}
		})
	}
}
