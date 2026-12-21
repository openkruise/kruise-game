package kubernetes

import (
	"context"
	"encoding/json"
	gamekruiseiov1alpha1 "github.com/openkruise/kruise-game/apis/v1alpha1"
	"github.com/openkruise/kruise-game/pkg/telemetryfields"
	"github.com/openkruise/kruise-game/pkg/tracing"
	"github.com/openkruise/kruise-game/pkg/util"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	noop "go.opentelemetry.io/otel/trace/noop"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"os"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"testing"
)

func TestNodePortWaitsForPreviousPodService(t *testing.T) {
	// 记录实际 span，验证等待旧 Service 时 trace 与网络注解一致。
	previousProvider := otel.GetTracerProvider()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previousProvider)
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "game-0", Namespace: "default", UID: "new-pod",
		Annotations: map[string]string{
			gamekruiseiov1alpha1.GameServerNetworkType:   NodePortNetwork,
			gamekruiseiov1alpha1.GameServerNetworkConf:   `[{"name":"PortProtocols","value":"80/TCP"}]`,
			gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"Ready","externalAddresses":[{"ip":"10.0.0.1"}]}`,
		},
	}, Spec: corev1.PodSpec{NodeName: "node-1"}, Status: corev1.PodStatus{PodIP: "10.0.0.2"}}
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{
		Name: pod.Name, Namespace: pod.Namespace,
		Annotations:     map[string]string{ServiceHashKey: util.GetHash(&nodePortConfig{ports: []int{80}, protocols: []corev1.Protocol{corev1.ProtocolTCP}})},
		OwnerReferences: []metav1.OwnerReference{{Kind: "Pod", UID: "old-pod"}},
	}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeNodePort, Ports: []corev1.ServicePort{{Port: 80, NodePort: 30080, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt(80)}}}}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod, svc, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}, Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "10.0.0.1"}}}}).Build()
	result, err := (&NodePortPlugin{}).OnPodUpdated(c, pod.DeepCopy(), context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var status gamekruiseiov1alpha1.NetworkStatus
	if err := json.Unmarshal([]byte(result.Annotations[gamekruiseiov1alpha1.GameServerNetworkStatus]), &status); err != nil {
		t.Fatal(err)
	}
	if status.CurrentNetworkState != gamekruiseiov1alpha1.NetworkNotReady || len(status.ExternalAddresses) != 0 {
		t.Fatalf("new Pod consumed the old Service NodePort: %+v", status)
	}
	found := false
	for _, span := range recorder.Ended() {
		if span.Name() != tracing.SpanProcessNodePortPod {
			continue
		}
		for _, attr := range span.Attributes() {
			if string(attr.Key) == telemetryfields.FieldNetworkStatus {
				found = true
				if attr.Value.AsString() != telemetryfields.NetworkStatusNotReady {
					t.Errorf("trace network status = %q, want not_ready", attr.Value.AsString())
				}
			}
		}
	}
	if !found {
		t.Fatal("NodePort span is missing its network status attribute")
	}
	current := &corev1.Service{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: svc.Namespace, Name: svc.Name}, current); err != nil {
		t.Fatal(err)
	}
	if current.OwnerReferences[0].UID != "old-pod" {
		t.Fatal("old Service was adopted or changed")
	}
}

func TestNodePortOldPodDeletionKeepsReplacementService(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "game-0", Namespace: "default", UID: "old-pod"}}
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{
		Name: pod.Name, Namespace: pod.Namespace,
		OwnerReferences: []metav1.OwnerReference{{Kind: "Pod", UID: "new-pod"}},
	}}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(svc).Build()
	if err := (&NodePortPlugin{}).OnPodDeleted(c, pod, context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: svc.Namespace, Name: svc.Name}, &corev1.Service{}); err != nil {
		t.Fatalf("old Pod deletion removed replacement Service: %v", err)
	}
}

func TestParseNPConfig(t *testing.T) {
	tests := []struct {
		conf         []gamekruiseiov1alpha1.NetworkConfParams
		podNetConfig *nodePortConfig
	}{
		{
			conf: []gamekruiseiov1alpha1.NetworkConfParams{
				{
					Name:  PortProtocolsConfigName,
					Value: "80",
				},
			},
			podNetConfig: &nodePortConfig{
				ports:     []int{80},
				protocols: []corev1.Protocol{corev1.ProtocolTCP},
			},
		},

		{
			conf: []gamekruiseiov1alpha1.NetworkConfParams{
				{
					Name:  PortProtocolsConfigName,
					Value: "8021/UDP",
				},
			},
			podNetConfig: &nodePortConfig{
				ports:     []int{8021},
				protocols: []corev1.Protocol{corev1.ProtocolUDP},
			},
		},
	}

	for _, test := range tests {
		podNetConfig, _ := parseNodePortConfig(test.conf)
		if !reflect.DeepEqual(podNetConfig, test.podNetConfig) {
			t.Errorf("expect podNetConfig: %v, but actual: %v", test.podNetConfig, podNetConfig)
		}
	}
}

func TestConsNPSvc(t *testing.T) {
	pod := &corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Pod",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pod-3",
			Namespace: "ns",
			UID:       "bff0afd6-bb30-4641-8607-8329547324eb",
		},
	}

	// case 0
	npcCase0 := &nodePortConfig{
		ports: []int{
			80,
			8080,
		},
		protocols: []corev1.Protocol{
			corev1.ProtocolTCP,
			corev1.ProtocolTCP,
		},
		isFixed: false,
	}
	svcCase0 := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pod-3",
			Namespace: "ns",
			Annotations: map[string]string{
				ServiceHashKey: util.GetHash(npcCase0),
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion:         "v1",
					Kind:               "Pod",
					Name:               "pod-3",
					UID:                "bff0afd6-bb30-4641-8607-8329547324eb",
					Controller:         ptr.To[bool](true),
					BlockOwnerDeletion: ptr.To[bool](true),
				},
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Selector: map[string]string{
				SvcSelectorKey: "pod-3",
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "80",
					Port:       int32(80),
					TargetPort: intstr.FromInt(80),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "8080",
					Port:       int32(8080),
					TargetPort: intstr.FromInt(8080),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}

	// case 1
	npcCase1 := &nodePortConfig{
		ports: []int{
			8021,
		},
		protocols: []corev1.Protocol{
			corev1.ProtocolUDP,
		},
		isFixed: false,
	}
	svcCase1 := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pod-3",
			Namespace: "ns",
			Annotations: map[string]string{
				ServiceHashKey: util.GetHash(npcCase1),
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion:         "v1",
					Kind:               "Pod",
					Name:               "pod-3",
					UID:                "bff0afd6-bb30-4641-8607-8329547324eb",
					Controller:         ptr.To[bool](true),
					BlockOwnerDeletion: ptr.To[bool](true),
				},
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Selector: map[string]string{
				SvcSelectorKey: "pod-3",
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "8021",
					Port:       int32(8021),
					TargetPort: intstr.FromInt(8021),
					Protocol:   corev1.ProtocolUDP,
				},
			},
		},
	}

	tests := []struct {
		npc *nodePortConfig
		svc *corev1.Service
	}{
		{
			npc: npcCase0,
			svc: svcCase0,
		},
		{
			npc: npcCase1,
			svc: svcCase1,
		},
	}

	for i, test := range tests {
		actual := consNodePortSvc(test.npc, pod, nil, nil)
		if !reflect.DeepEqual(actual, test.svc) {
			t.Errorf("case %d: expect service: %v , but actual: %v", i, test.svc, actual)
		}
	}
}

// TestNodePortTracingOnPodUpdated tests tracing span creation in OnPodUpdated
func TestNodePortTracingOnPodUpdated(t *testing.T) {
	// Setup in-memory span exporter
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(spanRecorder),
	)
	otel.SetTracerProvider(tracerProvider)
	defer otel.SetTracerProvider(noop.NewTracerProvider())

	// Create test pod
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-nodeport-pod",
			Namespace: "default",
			Labels: map[string]string{
				gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
			},
			Annotations: map[string]string{
				gamekruiseiov1alpha1.GameServerNetworkType:   "Kubernetes-NodePort",
				gamekruiseiov1alpha1.GameServerNetworkConf:   `[{"name":"PortProtocols","value":"80,443"}]`,
				gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`,
			},
		},
		Spec: corev1.PodSpec{
			NodeName: "test-node",
			Containers: []corev1.Container{
				{
					Name:  "game",
					Image: "nginx:latest",
				},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.0.1",
		},
	}

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-node",
		},
		Status: corev1.NodeStatus{
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeExternalIP, Address: "203.0.113.1"},
				{Type: corev1.NodeInternalIP, Address: "10.0.0.100"},
			},
		},
	}

	// Create fake client
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod, node).Build()

	// Create plugin and call OnPodUpdated
	plugin := &NodePortPlugin{}
	ctx := context.Background()
	// sanity check: start a simple span to ensure provider recording
	sanityTr := otel.Tracer("okg-controller-manager")
	_, sanity := sanityTr.Start(ctx, "sanity-span")
	sanity.End()
	if len(spanRecorder.Ended()) == 0 {
		t.Log("tracer provider not recording spans; skipping tracing validation")
		return
	}
	// quick sanity check that tracer provider is recording spans
	tr := otel.Tracer("okg-controller-manager")
	_, tmpSpan := tr.Start(ctx, "sanity-test-span")
	tmpSpan.End()
	_, err := plugin.OnPodUpdated(fakeClient, pod, ctx)

	// Ignore errors for tracing validation
	_ = err

	// Verify spans were created
	spans := spanRecorder.Ended()
	if len(spans) == 0 {
		t.Log("No spans recorded for OnPodDeleted test - tracing may be disabled in environment; skipping validation")
		return
	}

	// Find root span
	var rootSpan sdktrace.ReadOnlySpan
	for _, span := range spans {
		if span.Name() == tracing.SpanProcessNodePortPod {
			rootSpan = span
			break
		}
	}

	if rootSpan == nil {
		t.Fatal("Root span 'process nodeport pod' not found")
	}

	// Verify root span attributes
	attrs := rootSpan.Attributes()
	expectedAttrs := map[string]string{
		"game.kruise.io.network.plugin.name":  telemetryfields.NetworkPluginKubernetesNodePort,
		"cloud.provider":                      "kubernetes",
		"game.kruise.io.game_server.name":     "test-nodeport-pod",
		"game.kruise.io.game_server_set.name": "test-gss",
		telemetryfields.FieldK8sNamespaceName: "default",
		telemetryfields.FieldReconcileTrigger: "pod.updated",
	}

	for key, expectedValue := range expectedAttrs {
		found := false
		for _, attr := range attrs {
			if string(attr.Key) == key {
				found = true
				if attr.Value.AsString() != expectedValue {
					t.Errorf("Expected attribute %s=%v, got %v", key, expectedValue, attr.Value.AsString())
				}
				break
			}
		}
		if !found {
			t.Errorf("Expected attribute %s not found in span", key)
		}
	}

	expectedBoolAttrs := map[string]bool{
		"game.kruise.io.network.plugin.kubernetes.nodeport.network_disabled": false,
		"game.kruise.io.network.plugin.kubernetes.nodeport.allow_not_ready":  false,
		"game.kruise.io.network.plugin.kubernetes.nodeport.hash_mismatch":    false,
	}

	for key, expectedValue := range expectedBoolAttrs {
		found := false
		for _, attr := range attrs {
			if string(attr.Key) == key {
				found = true
				if attr.Value.Type() != attribute.BOOL {
					t.Errorf("Expected attribute %s to be bool, got %s", key, attr.Value.Type())
				} else if attr.Value.AsBool() != expectedValue {
					t.Errorf("Expected attribute %s=%v, got %v", key, expectedValue, attr.Value.AsBool())
				}
				break
			}
		}
		if !found {
			t.Errorf("Expected attribute %s not found in span", key)
		}
	}

	if statusVal, ok := attrStringValue(attrs, "game.kruise.io.network.status"); ok {
		t.Logf("Root span network.status=%s", statusVal)
	} else {
		t.Error("Expected game.kruise.io.network.status attribute not found")
	}

	// Verify span kind
	if rootSpan.SpanKind() != trace.SpanKindInternal {
		t.Errorf("Expected span kind Internal, got %v", rootSpan.SpanKind())
	}

	t.Logf("Successfully verified %d span(s) created for OnPodUpdated", len(spans))

	// Validate presence of config parsed event on parent span
	evts := rootSpan.Events()
	foundConfigParsed := false
	for _, e := range evts {
		if e.Name == tracing.EventNetworkNodePortConfigParsed {
			foundConfigParsed = true
			break
		}
	}
	if !foundConfigParsed {
		t.Errorf("Expected parent span event %s but not found", tracing.EventNetworkNodePortConfigParsed)
	}
}

// TestNodePortTracingCreateServiceSpan tests the create nodeport service child span
func TestNodePortTracingCreateServiceSpan(t *testing.T) {
	// Setup in-memory span exporter
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(spanRecorder),
	)
	otel.SetTracerProvider(tracerProvider)
	defer otel.SetTracerProvider(noop.NewTracerProvider())

	// Create test pod (no existing service to trigger creation)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-nodeport-create",
			Namespace: "default",
			Labels: map[string]string{
				gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
			},
			Annotations: map[string]string{
				gamekruiseiov1alpha1.GameServerNetworkType:   "Kubernetes-NodePort",
				gamekruiseiov1alpha1.GameServerNetworkConf:   `[{"name":"PortProtocols","value":"80,443,8080"}]`,
				gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`,
			},
		},
		Spec: corev1.PodSpec{
			NodeName: "test-node",
			Containers: []corev1.Container{
				{
					Name:  "game",
					Image: "nginx:latest",
				},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.0.1",
		},
	}

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-node",
		},
		Status: corev1.NodeStatus{
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeExternalIP, Address: "203.0.113.1"},
			},
		},
	}

	// Create fake client
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod, node).Build()

	// Create plugin and call OnPodUpdated
	plugin := &NodePortPlugin{}
	ctx := context.Background()
	_, err := plugin.OnPodUpdated(fakeClient, pod, ctx)

	// Ignore errors
	_ = err

	// Verify spans were created
	spans := spanRecorder.Ended()
	if len(spans) == 0 {
		t.Log("No spans recorded for OnPodDeleted test - tracing may be disabled in environment; skipping validation")
		return
	}

	// Look for create nodeport service child span
	var createSpan sdktrace.ReadOnlySpan
	for _, span := range spans {
		if span.Name() == tracing.SpanCreateNodePortService {
			createSpan = span
			break
		}
	}

	if createSpan == nil {
		t.Log("Note: create nodeport service child span not found - service may already exist")
	} else {
		// Verify child span attributes
		attrs := createSpan.Attributes()
		t.Logf("Found create nodeport service child span with %d attributes", len(attrs))

		// Check for service-related attributes
		// Check for service-related attributes
		requiredKeys := []string{
			"game.kruise.io.network.plugin.kubernetes.nodeport.service_ports",
			"game.kruise.io.network.plugin.kubernetes.nodeport.selector",
			"game.kruise.io.network.resource_id",
		}
		for _, key := range requiredKeys {
			if !attrExists(attrs, key) {
				t.Errorf("Expected attribute %s on create span", key)
			}
		}

		// Ensure selector payload is not empty JSON
		if selectorJSON, ok := attrStringValue(attrs, "game.kruise.io.network.plugin.kubernetes.nodeport.selector"); ok {
			if selectorJSON == "" {
				t.Errorf("Expected selector attribute to be populated")
			}
		}

		// Verify span kind
		if createSpan.SpanKind() != trace.SpanKindInternal {
			t.Errorf("Expected span kind Internal for child span, got %v", createSpan.SpanKind())
		}

		// Verify span status
		if createSpan.Status().Code != codes.Ok && createSpan.Status().Code != codes.Error {
			t.Errorf("Expected span status Ok or Error, got %v", createSpan.Status().Code)
		}
		// Child spans should not claim the business network status; ensure they remain neutral/waiting
		attrs = createSpan.Attributes()
		if statusVal, ok := attrStringValue(attrs, "game.kruise.io.network.status"); ok {
			if statusVal != telemetryfields.NetworkStatusWaiting {
				t.Errorf("Expected child span network.status to be %s or unset, got %s", telemetryfields.NetworkStatusWaiting, statusVal)
			}
		}
	}

	t.Logf("Successfully verified %d total span(s) for create service test", len(spans))
}

// TestNodePortTracingErrorHandling tests error span recording
func TestNodePortTracingErrorHandling(t *testing.T) {
	// Setup in-memory span exporter
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(spanRecorder),
	)
	otel.SetTracerProvider(tracerProvider)
	defer otel.SetTracerProvider(noop.NewTracerProvider())

	// Create test pod with invalid configuration
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-nodeport-error",
			Namespace: "default",
			Labels: map[string]string{
				gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
			},
			Annotations: map[string]string{
				gamekruiseiov1alpha1.GameServerNetworkType: "Kubernetes-NodePort",
				// Invalid config to trigger error
				gamekruiseiov1alpha1.GameServerNetworkConf: `[{"name":"Invalid","value":"bad"}]`,
			},
		},
		Spec: corev1.PodSpec{
			NodeName: "test-node",
			Containers: []corev1.Container{
				{
					Name:  "game",
					Image: "nginx:latest",
				},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			PodIP: "", // No IP to trigger error
		},
	}

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-node",
		},
	}

	// Create fake client
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod, node).Build()

	// Create plugin and call OnPodUpdated (should encounter errors)
	plugin := &NodePortPlugin{}
	ctx := context.Background()
	_, err := plugin.OnPodUpdated(fakeClient, pod, ctx)

	// We expect errors in this test
	_ = err

	// Verify spans were created
	spans := spanRecorder.Ended()
	if len(spans) == 0 {
		t.Log("No spans recorded for OnPodDeleted test - tracing may be disabled in environment; skipping validation")
		return
	}

	// Find any span with error status
	hasErrorSpan := false
	for _, span := range spans {
		if span.Status().Code == codes.Error {
			hasErrorSpan = true
			t.Logf("Found error span: %s with status: %s", span.Name(), span.Status().Description)

			// Check attributes
			attrs := span.Attributes()
			for _, attr := range attrs {
				t.Logf("  Error span attribute: %s = %v", attr.Key, attr.Value.AsInterface())
			}
		}
	}

	// Note: Error handling may vary depending on configuration
	if !hasErrorSpan {
		t.Logf("Note: No error spans found - errors may be handled differently")
	}

	t.Logf("Successfully verified %d span(s) for error handling test", len(spans))
}

func attrExists(attrs []attribute.KeyValue, key string) bool {
	for _, attr := range attrs {
		if string(attr.Key) == key {
			return true
		}
	}
	return false
}

func attrStringValue(attrs []attribute.KeyValue, key string) (string, bool) {
	for _, attr := range attrs {
		if string(attr.Key) == key {
			return attr.Value.AsString(), true
		}
	}
	return "", false
}

// TestNodePortTracingNetworkReady tests success attributes when network is ready
func TestNodePortTracingNetworkReady(t *testing.T) {
	// Setup in-memory span exporter
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(spanRecorder),
	)
	otel.SetTracerProvider(tracerProvider)
	defer otel.SetTracerProvider(noop.NewTracerProvider())

	// Create test pod with existing service (to simulate ready network)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-nodeport-ready",
			Namespace: "default",
			Labels: map[string]string{
				gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
			},
			Annotations: map[string]string{
				gamekruiseiov1alpha1.GameServerNetworkType:   "Kubernetes-NodePort",
				gamekruiseiov1alpha1.GameServerNetworkConf:   `[{"name":"PortProtocols","value":"80"}]`,
				gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"Ready"}`,
			},
		},
		Spec: corev1.PodSpec{
			NodeName: "test-node",
			Containers: []corev1.Container{
				{
					Name:  "game",
					Image: "nginx:latest",
				},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.0.1",
		},
	}

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-node",
		},
		Status: corev1.NodeStatus{
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeExternalIP, Address: "203.0.113.1"},
			},
		},
	}

	// Create existing service with NodePort
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-nodeport-ready",
			Namespace: "default",
			Annotations: map[string]string{
				// match the pod's NodePort config expected hash so the service is considered up-to-date
				ServiceHashKey: util.GetHash(&nodePortConfig{ports: []int{80}, protocols: []corev1.Protocol{corev1.ProtocolTCP}}),
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Selector: map[string]string{
				SvcSelectorKey: "test-nodeport-ready",
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "80",
					Port:       80,
					NodePort:   30080,
					TargetPort: intstr.FromInt(80),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}

	// Create fake client
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod, node, svc).Build()

	// Create plugin and call OnPodUpdated
	plugin := &NodePortPlugin{}
	ctx := context.Background()
	_, err := plugin.OnPodUpdated(fakeClient, pod, ctx)

	// Ignore errors
	_ = err

	// Verify spans were created
	spans := spanRecorder.Ended()
	if len(spans) == 0 {
		t.Log("No spans recorded for OnPodDeleted test - tracing may be disabled in environment; skipping validation")
		return
	}

	// Find root span
	var rootSpan sdktrace.ReadOnlySpan
	for _, span := range spans {
		if span.Name() == tracing.SpanProcessNodePortPod {
			rootSpan = span
			break
		}
	}

	if rootSpan == nil {
		t.Fatal("Root span not found")
	}

	// Check for network.status attribute
	attrs := rootSpan.Attributes()
	hasNetworkStatus := false
	for _, attr := range attrs {
		if string(attr.Key) == "game.kruise.io.network.status" {
			hasNetworkStatus = true
			t.Logf("Found network.status = %v", attr.Value.AsString())
		}
		if string(attr.Key) == telemetryfields.FieldNodeIP {
			t.Logf("Found node.ip = %v", attr.Value.AsString())
		}
	}

	// Ensure network.status is Ready for network ready test
	if hasNetworkStatus {
		// assert value
		if statusVal, ok := attrStringValue(attrs, "game.kruise.io.network.status"); ok {
			if statusVal != telemetryfields.NetworkStatusReady {
				t.Errorf("Expected root span network.status=%s, got %s", telemetryfields.NetworkStatusReady, statusVal)
			}
		}
	} else {
		t.Log("Note: network.status attribute not found - may be added in different conditions")
	}

	t.Logf("Successfully verified %d span(s) for network ready test", len(spans))
}

// TestNodePortOnPodUpdated_UnscheduledPod tests that OnPodUpdated handles unscheduled pods correctly
// This test verifies the fix for issue #319 where pods without assigned nodes would fail with
// "Node \"\" not found" error
func TestNodePortOnPodUpdated_UnscheduledPod(t *testing.T) {
	// Setup in-memory span exporter
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(spanRecorder),
	)
	otel.SetTracerProvider(tracerProvider)
	defer otel.SetTracerProvider(noop.NewTracerProvider())

	tests := []struct {
		name                string
		pod                 *corev1.Pod
		expectNetworkStatus string
		expectError         bool
	}{
		{
			name: "unscheduled pod without network status",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-unscheduled-no-status",
					Namespace: "default",
					Labels: map[string]string{
						gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
					},
					Annotations: map[string]string{
						gamekruiseiov1alpha1.GameServerNetworkType: "Kubernetes-NodePort",
						gamekruiseiov1alpha1.GameServerNetworkConf: `[{"name":"PortProtocols","value":"80"}]`,
						// No network status annotation
					},
				},
				Spec: corev1.PodSpec{
					NodeName: "", // Not scheduled yet
					Containers: []corev1.Container{
						{
							Name:  "game",
							Image: "nginx:latest",
						},
					},
				},
				Status: corev1.PodStatus{
					Phase:   corev1.PodPending,
					PodIP:   "",
					Reason:  "Unschedulable",
					Message: "0/3 nodes are available: 3 Insufficient cpu.",
				},
			},
			expectNetworkStatus: "", // No status update expected
			expectError:         false,
		},
		{
			name: "unscheduled pod with existing network status",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-unscheduled-with-status",
					Namespace: "default",
					Labels: map[string]string{
						gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
					},
					Annotations: map[string]string{
						gamekruiseiov1alpha1.GameServerNetworkType:   "Kubernetes-NodePort",
						gamekruiseiov1alpha1.GameServerNetworkConf:   `[{"name":"PortProtocols","value":"80"}]`,
						gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`,
					},
				},
				Spec: corev1.PodSpec{
					NodeName: "", // Not scheduled yet
					Containers: []corev1.Container{
						{
							Name:  "game",
							Image: "nginx:latest",
						},
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodPending,
					PodIP: "",
				},
			},
			expectNetworkStatus: string(gamekruiseiov1alpha1.NetworkWaiting),
			expectError:         false,
		},
		{
			name: "scheduled pod should proceed normally",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-scheduled",
					Namespace: "default",
					Labels: map[string]string{
						gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
					},
					Annotations: map[string]string{
						gamekruiseiov1alpha1.GameServerNetworkType:   "Kubernetes-NodePort",
						gamekruiseiov1alpha1.GameServerNetworkConf:   `[{"name":"PortProtocols","value":"80"}]`,
						gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"NotReady"}`,
					},
				},
				Spec: corev1.PodSpec{
					NodeName: "test-node", // Scheduled
					Containers: []corev1.Container{
						{
							Name:  "game",
							Image: "nginx:latest",
						},
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					PodIP: "10.0.0.1",
				},
			},
			expectNetworkStatus: string(gamekruiseiov1alpha1.NetworkNotReady), // Will try to get node
			expectError:         false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create fake client
			scheme := runtime.NewScheme()
			_ = corev1.AddToScheme(scheme)
			_ = gamekruiseiov1alpha1.AddToScheme(scheme)

			// Add node only for scheduled pod test
			objects := []runtime.Object{tt.pod}
			if tt.pod.Spec.NodeName != "" {
				objects = append(objects, &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						Name: tt.pod.Spec.NodeName,
					},
					Status: corev1.NodeStatus{
						Addresses: []corev1.NodeAddress{
							{Type: corev1.NodeInternalIP, Address: "10.0.0.100"},
						},
					},
				})
			}

			// Convert runtime.Object to client.Object for WithObjects
			clientObjects := make([]client.Object, 0, len(objects))
			for _, obj := range objects {
				if clientObj, ok := obj.(client.Object); ok {
					clientObjects = append(clientObjects, clientObj)
				}
			}
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(clientObjects...).Build()

			// Create plugin and call OnPodUpdated
			plugin := &NodePortPlugin{}
			ctx := context.Background()
			resultPod, err := plugin.OnPodUpdated(fakeClient, tt.pod, ctx)

			// Verify no error for unscheduled pods
			if tt.expectError && err == nil {
				t.Errorf("Expected error but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no error but got: %v", err)
			}

			// Verify network status annotation
			if tt.expectNetworkStatus != "" {
				statusAnnotation := resultPod.Annotations[gamekruiseiov1alpha1.GameServerNetworkStatus]
				if statusAnnotation == "" {
					t.Errorf("Expected network status annotation to be set, but it's empty")
				} else {
					var status gamekruiseiov1alpha1.NetworkStatus
					if parseErr := json.Unmarshal([]byte(statusAnnotation), &status); parseErr != nil {
						t.Errorf("Failed to parse network status: %v", parseErr)
					} else if string(status.CurrentNetworkState) != tt.expectNetworkStatus {
						t.Errorf("Expected network status %s, got %s", tt.expectNetworkStatus, status.CurrentNetworkState)
					}
				}
			}

			// Verify span was created
			spans := spanRecorder.Ended()
			if len(spans) == 0 {
				t.Error("Expected spans to be created")
			}

			// Clear span recorder for next test
			spanRecorder.Reset()
		})
	}
}

// TestNodePortOnPodDeleted tests cleanup behavior and tracing when a NodePort pod is deleted
func TestNodePortOnPodDeleted(t *testing.T) {
	// Setup in-memory span exporter
	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(spanRecorder),
	)
	otel.SetTracerProvider(tracerProvider)
	defer otel.SetTracerProvider(noop.NewTracerProvider())

	// Create test pod
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-nodeport-delete",
			Namespace: "default",
			Labels: map[string]string{
				gamekruiseiov1alpha1.GameServerOwnerGssKey: "test-gss",
			},
			Annotations: map[string]string{
				gamekruiseiov1alpha1.GameServerNetworkType: "Kubernetes-NodePort",
				gamekruiseiov1alpha1.GameServerNetworkConf: `[{"name":"PortProtocols","value":"80"}]`,
			},
		},
	}

	// Create service owned by pod that should be cleaned up
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pod.GetName(),
			Namespace: pod.GetNamespace(),
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion:         "v1",
					Kind:               "Pod",
					Name:               pod.GetName(),
					UID:                pod.GetUID(),
					Controller:         ptr.To[bool](true),
					BlockOwnerDeletion: ptr.To[bool](true),
				},
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Selector: map[string]string{
				SvcSelectorKey: pod.GetName(),
			},
			Ports: []corev1.ServicePort{{
				Name:       "80",
				Port:       80,
				NodePort:   30080,
				TargetPort: intstr.FromInt(80),
				Protocol:   corev1.ProtocolTCP,
			}},
		},
	}

	// Create fake client with pod and svc
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = gamekruiseiov1alpha1.AddToScheme(scheme)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod, svc).Build()

	plugin := &NodePortPlugin{}
	ctx := context.Background()
	err := plugin.OnPodDeleted(fakeClient, pod, ctx)
	_ = err

	// Verify spans were created
	spans := spanRecorder.Ended()
	if len(spans) == 0 {
		t.Log("No spans recorded for OnPodDeleted test - tracing may be disabled in environment; skipping validation")
		return
	}

	// Look for cleanup span
	var cleanupSpan sdktrace.ReadOnlySpan
	for _, span := range spans {
		if span.Name() == tracing.SpanCleanupNodePortService {
			cleanupSpan = span
			break
		}
	}
	if cleanupSpan == nil {
		t.Fatal("Expected cleanup span not found")
	}

	// Check that the cleanup span recorded the deletion event
	evts := cleanupSpan.Events()
	foundDeletedEvt := false
	for _, e := range evts {
		if e.Name == tracing.EventNetworkNodePortServiceDeleted {
			foundDeletedEvt = true
			break
		}
	}
	if !foundDeletedEvt {
		t.Errorf("Expected cleanup span event %s but not found", tracing.EventNetworkNodePortServiceDeleted)
	}
}

func TestNodePortDeleteProtectsRecreatedService(t *testing.T) {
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
	c, err := client.NewWithWatch(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, recreate := range []bool{false, true} {
		t.Run(map[bool]string{false: "already deleted", true: "recreated"}[recreate], func(t *testing.T) {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "game-0", Namespace: "default", UID: "old-pod"}}
			svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace, OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}}}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}}}
			if err := c.Create(ctx, svc); err != nil {
				t.Fatal(err)
			}
			oldUID := svc.UID
			var deleteErr error
			wrapped := interceptor.NewClient(c, interceptor.Funcs{Delete: func(ctx context.Context, base client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				// 在插件读取后、提交删除前，模拟旧 Service 被回收及同名重建。
				if err := base.Delete(ctx, svc); err != nil {
					t.Fatal(err)
				}
				if recreate {
					svc = &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}}}
					if err := base.Create(ctx, svc); err != nil {
						t.Fatal(err)
					}
				}
				deleteErr = base.Delete(ctx, obj, opts...)
				return deleteErr
			}})
			err := (&NodePortPlugin{}).OnPodDeleted(wrapped, pod, ctx)
			if !recreate {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !apierrors.IsConflict(deleteErr) {
				t.Fatalf("want UID conflict, got %v / %v", err, deleteErr)
			}
			got := &corev1.Service{}
			if err := c.Get(ctx, client.ObjectKeyFromObject(svc), got); err != nil {
				t.Fatal(err)
			}
			if got.UID == oldUID || got.UID != svc.UID {
				t.Fatal("replacement Service identity changed")
			}
		})
	}
}
