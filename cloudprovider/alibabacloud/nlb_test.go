package alibabacloud

import (
	"context"
	"encoding/json"
	"fmt"
	gamekruiseiov1alpha1 "github.com/openkruise/kruise-game/apis/v1alpha1"
	provideroptions "github.com/openkruise/kruise-game/cloudprovider/options"
	"github.com/openkruise/kruise-game/pkg/tracing"
	"github.com/openkruise/kruise-game/pkg/util"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"os"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sync"
	"testing"
)

func TestNLBAllocateDeAllocate(t *testing.T) {
	test := struct {
		lbIds []string
		nlb   *NlbPlugin
		num   int
	}{
		lbIds: []string{"xxx-A"},
		nlb: &NlbPlugin{
			maxPort:     int32(712),
			minPort:     int32(512),
			cache:       make(map[string]portAllocated),
			podAllocate: make(map[string]string),
			mutex:       sync.RWMutex{},
		},
		num: 3,
	}

	ctx := context.Background()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "xxx", Namespace: "xxx"}}
	podKey := pod.Namespace + "/" + pod.Name
	lbId, ports := test.nlb.allocate(ctx, pod, test.lbIds, test.num)
	if _, exist := test.nlb.podAllocate[podKey]; !exist {
		t.Errorf("podAllocate[%s] is empty after allocated", podKey)
	}
	for _, port := range ports {
		if port > test.nlb.maxPort || port < test.nlb.minPort {
			t.Errorf("allocate port %d, unexpected", port)
		}
		if test.nlb.cache[lbId][port] == false {
			t.Errorf("Allocate port %d failed", port)
		}
	}
	test.nlb.deAllocate(podKey)
	for _, port := range ports {
		if test.nlb.cache[lbId][port] == true {
			t.Errorf("deAllocate port %d failed", port)
		}
	}
	if _, exist := test.nlb.podAllocate[podKey]; exist {
		t.Errorf("podAllocate[%s] is not empty after deallocated", podKey)
	}
}

func TestParseNlbConfig(t *testing.T) {
	tests := []struct {
		conf      []gamekruiseiov1alpha1.NetworkConfParams
		nlbConfig *nlbConfig
	}{
		{
			conf: []gamekruiseiov1alpha1.NetworkConfParams{
				{
					Name:  NlbIdsConfigName,
					Value: "xxx-A",
				},
				{
					Name:  PortProtocolsConfigName,
					Value: "80",
				},
				{
					Name:  LBHealthCheckFlagConfigName,
					Value: "On",
				},
				{
					Name:  LBHealthCheckTypeConfigName,
					Value: "HTTP",
				},
				{
					Name:  LBHealthCheckConnectPortConfigName,
					Value: "6000",
				},
				{
					Name:  LBHealthCheckConnectTimeoutConfigName,
					Value: "100",
				},
				{
					Name:  LBHealthCheckIntervalConfigName,
					Value: "30",
				},
				{
					Name:  LBHealthCheckUriConfigName,
					Value: "/another?valid",
				},
				{
					Name:  LBHealthCheckDomainConfigName,
					Value: "www.test.com",
				},
				{
					Name:  LBHealthCheckMethodConfigName,
					Value: "HEAD",
				},
				{
					Name:  LBHealthyThresholdConfigName,
					Value: "5",
				},
				{
					Name:  LBUnhealthyThresholdConfigName,
					Value: "5",
				},
			},
			nlbConfig: &nlbConfig{
				lbIds:       []string{"xxx-A"},
				targetPorts: []int{80},
				protocols:   []corev1.Protocol{corev1.ProtocolTCP},
				isFixed:     false,
				nlbHealthConfig: &nlbHealthConfig{
					lBHealthCheckFlag:           "on",
					lBHealthCheckType:           "http",
					lBHealthCheckConnectPort:    "6000",
					lBHealthCheckConnectTimeout: "100",
					lBHealthCheckInterval:       "30",
					lBHealthCheckUri:            "/another?valid",
					lBHealthCheckDomain:         "www.test.com",
					lBHealthCheckMethod:         "head",
					lBHealthyThreshold:          "5",
					lBUnhealthyThreshold:        "5",
				},
			},
		},
		{
			conf: []gamekruiseiov1alpha1.NetworkConfParams{
				{
					Name:  NlbIdsConfigName,
					Value: "xxx-A,xxx-B,",
				},
				{
					Name:  PortProtocolsConfigName,
					Value: "81/UDP,82,83/TCP",
				},
				{
					Name:  FixedConfigName,
					Value: "true",
				},
			},
			nlbConfig: &nlbConfig{
				lbIds:       []string{"xxx-A", "xxx-B"},
				targetPorts: []int{81, 82, 83},
				protocols:   []corev1.Protocol{corev1.ProtocolUDP, corev1.ProtocolTCP, corev1.ProtocolTCP},
				isFixed:     true,
				nlbHealthConfig: &nlbHealthConfig{
					lBHealthCheckFlag:           "on",
					lBHealthCheckType:           "tcp",
					lBHealthCheckConnectPort:    "0",
					lBHealthCheckConnectTimeout: "5",
					lBHealthCheckInterval:       "10",
					lBUnhealthyThreshold:        "2",
					lBHealthyThreshold:          "2",
					lBHealthCheckUri:            "",
					lBHealthCheckDomain:         "",
					lBHealthCheckMethod:         "",
				},
			},
		},
	}

	for i, test := range tests {
		sc, err := parseNlbConfig(test.conf)
		if err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(test.nlbConfig, sc.nlbConfig) {
			t.Errorf("case %d: lbId expect: %v, actual: %v", i, test.nlbConfig, sc)
		}
	}
}

func TestNlbPlugin_consSvc(t *testing.T) {
	loadBalancerClass := "alibabacloud.com/nlb"
	type fields struct {
		maxPort     int32
		minPort     int32
		cache       map[string]portAllocated
		podAllocate map[string]string
	}
	type args struct {
		config *nlbConfig
		pod    *corev1.Pod
		client client.Client
		ctx    context.Context
	}
	tests := []struct {
		name   string
		fields fields
		args   args
		want   *corev1.Service
	}{
		{
			name: "convert svc cache exist",
			fields: fields{
				maxPort: 3000,
				minPort: 1,
				cache: map[string]portAllocated{
					"default/test-pod": map[int32]bool{},
				},
				podAllocate: map[string]string{
					"default/test-pod": "clb-xxx:80,81",
				},
			},
			args: args{
				config: &nlbConfig{
					lbIds:       []string{"clb-xxx"},
					targetPorts: []int{82},
					protocols: []corev1.Protocol{
						corev1.ProtocolTCP,
					},
					isFixed: false,
					nlbHealthConfig: &nlbHealthConfig{
						lBHealthCheckFlag:           "on",
						lBHealthCheckType:           "tcp",
						lBHealthCheckConnectPort:    "0",
						lBHealthCheckConnectTimeout: "5",
						lBHealthCheckInterval:       "10",
						lBUnhealthyThreshold:        "2",
						lBHealthyThreshold:          "2",
						lBHealthCheckUri:            "",
						lBHealthCheckDomain:         "",
						lBHealthCheckMethod:         "",
					},
				},
				pod: &corev1.Pod{
					TypeMeta: metav1.TypeMeta{
						Kind:       "pod",
						APIVersion: "v1",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-pod",
						Namespace: "default",
						UID:       "32fqwfqfew",
					},
				},
				client: nil,
				ctx:    context.Background(),
			},
			want: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod",
					Namespace: "default",
					Labels: map[string]string{
						ServiceProxyName: "dummy",
					},
					Annotations: map[string]string{
						SlbListenerOverrideKey: "true",
						SlbIdAnnotationKey:     "clb-xxx",
						SlbConfigHashKey: util.GetHash(&nlbConfig{
							lbIds:       []string{"clb-xxx"},
							targetPorts: []int{82},
							protocols: []corev1.Protocol{
								corev1.ProtocolTCP,
							},
							isFixed: false,
							nlbHealthConfig: &nlbHealthConfig{
								lBHealthCheckFlag:           "on",
								lBHealthCheckType:           "tcp",
								lBHealthCheckConnectPort:    "0",
								lBHealthCheckConnectTimeout: "5",
								lBHealthCheckInterval:       "10",
								lBUnhealthyThreshold:        "2",
								lBHealthyThreshold:          "2",
								lBHealthCheckUri:            "",
								lBHealthCheckDomain:         "",
								lBHealthCheckMethod:         "",
							},
						}),
						LBHealthCheckFlagAnnotationKey:           "on",
						LBHealthCheckTypeAnnotationKey:           "tcp",
						LBHealthCheckConnectPortAnnotationKey:    "0",
						LBHealthCheckConnectTimeoutAnnotationKey: "5",
						LBHealthCheckIntervalAnnotationKey:       "10",
						LBUnhealthyThresholdAnnotationKey:        "2",
						LBHealthyThresholdAnnotationKey:          "2",
					},
					OwnerReferences: []metav1.OwnerReference{
						{
							APIVersion:         "v1",
							Kind:               "pod",
							Name:               "test-pod",
							UID:                "32fqwfqfew",
							Controller:         ptr.To[bool](true),
							BlockOwnerDeletion: ptr.To[bool](true),
						},
					},
				},
				Spec: corev1.ServiceSpec{
					Type:                  corev1.ServiceTypeLoadBalancer,
					ExternalTrafficPolicy: corev1.ServiceExternalTrafficPolicyTypeLocal,
					LoadBalancerClass:     &loadBalancerClass,
					Selector: map[string]string{
						SvcSelectorKey: "test-pod",
					},
					Ports: []corev1.ServicePort{{
						Name:     "82",
						Port:     80,
						Protocol: "TCP",
						TargetPort: intstr.IntOrString{
							Type:   0,
							IntVal: 82,
						},
					},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		c := &NlbPlugin{
			maxPort:     tt.fields.maxPort,
			minPort:     tt.fields.minPort,
			cache:       tt.fields.cache,
			podAllocate: tt.fields.podAllocate,
		}
		got, err := c.consSvc(&nlbServiceConfig{nlbConfig: tt.args.config}, tt.args.pod, tt.args.client, tt.args.ctx)
		if err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("consSvc() = %v, want %v", got, tt.want)
		}
	}
}

func TestNlbSpanAttrsCloudProvider(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name:      "test-pod",
		Namespace: "default",
	}}
	attrs := nlbSpanAttrs(pod)
	if val, ok := attrStringValueByKey(attrs, attribute.Key("cloud.provider")); !ok || val != "alibaba_cloud" {
		t.Fatalf("expected cloud.provider=alibaba_cloud, got %q (ok=%v)", val, ok)
	}
}

func TestAllocateNLBPortsSpanAttributes(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prevProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prevProvider)

	plugin := &NlbPlugin{
		maxPort:     110,
		minPort:     100,
		cache:       make(map[string]portAllocated),
		podAllocate: make(map[string]string),
	}
	ctx := context.Background()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "test-pod", Namespace: "default"}}

	lbID, ports := plugin.allocate(ctx, pod, []string{"lb-a"}, 1)
	if lbID == "" {
		t.Fatalf("expected an lbID to be allocated")
	}
	if len(ports) != 1 {
		t.Fatalf("expected 1 allocated port, got %d", len(ports))
	}

	spans := recorder.Ended()
	var allocateSpan sdktrace.ReadOnlySpan
	for _, span := range spans {
		if span.Name() == tracing.SpanAllocateNLBPorts {
			allocateSpan = span
			break
		}
	}
	if allocateSpan == nil {
		t.Fatalf("allocate nlb ports span not recorded")
	}

	attrs := allocateSpan.Attributes()
	if lbIDs, ok := attrStringSliceValueByKey(attrs, nlbAttrLBIDsKey); !ok || len(lbIDs) == 0 || lbIDs[0] != "lb-a" {
		t.Fatalf("expected attribute %s to include lb-a", nlbAttrLBIDsKey)
	}
	if val, ok := attrStringValueByKey(attrs, attribute.Key("cloud.provider")); !ok || val != "alibaba_cloud" {
		t.Fatalf("expected cloud.provider=alibaba_cloud, got %q (ok=%v)", val, ok)
	}
}

func TestNlbHealthCheckAttrs(t *testing.T) {
	cfg := &nlbHealthConfig{
		lBHealthCheckFlag:           "off",
		lBHealthCheckType:           "http",
		lBHealthCheckConnectPort:    "7001",
		lBHealthCheckConnectTimeout: "15",
		lBHealthCheckInterval:       "20",
		lBHealthCheckUri:            "/healthz",
		lBHealthCheckDomain:         "demo.kruise.io",
		lBHealthCheckMethod:         "get",
		lBHealthyThreshold:          "6",
		lBUnhealthyThreshold:        "4",
	}
	attrs := nlbHealthCheckAttrs(cfg)
	testCases := map[attribute.Key]string{
		nlbAttrHealthCheckFlagKey:     "off",
		nlbAttrHealthCheckTypeKey:     "http",
		nlbAttrHealthCheckPortKey:     "7001",
		nlbAttrHealthCheckTimeoutKey:  "15",
		nlbAttrHealthCheckIntervalKey: "20",
		nlbAttrHealthCheckURIKey:      "/healthz",
		nlbAttrHealthCheckDomainKey:   "demo.kruise.io",
		nlbAttrHealthCheckMethodKey:   "get",
		nlbAttrHealthyThresholdKey:    "6",
		nlbAttrUnhealthyThresholdKey:  "4",
	}
	for key, expected := range testCases {
		if val, ok := attrStringValueByKey(attrs, key); !ok || val != expected {
			t.Fatalf("expected %s=%s, got %q (ok=%v)", key, expected, val, ok)
		}
	}

	defaultCfg := &nlbHealthConfig{
		lBHealthCheckFlag:           "on",
		lBHealthCheckType:           "tcp",
		lBHealthCheckConnectPort:    "0",
		lBHealthCheckConnectTimeout: "5",
		lBHealthCheckInterval:       "10",
		lBHealthyThreshold:          "3",
		lBUnhealthyThreshold:        "2",
	}
	attrs = nlbHealthCheckAttrs(defaultCfg)
	if _, ok := attrStringValueByKey(attrs, nlbAttrHealthCheckURIKey); ok {
		t.Fatalf("expected URI attribute to be omitted when empty")
	}
	if _, ok := attrStringValueByKey(attrs, nlbAttrHealthCheckDomainKey); ok {
		t.Fatalf("expected domain attribute to be omitted when empty")
	}
	if _, ok := attrStringValueByKey(attrs, nlbAttrHealthCheckMethodKey); ok {
		t.Fatalf("expected method attribute to be omitted when empty")
	}
}

func attrStringValueByKey(attrs []attribute.KeyValue, key attribute.Key) (string, bool) {
	for _, attr := range attrs {
		if attr.Key == key {
			if attr.Value.Type() != attribute.STRING {
				return "", false
			}
			return attr.Value.AsString(), true
		}
	}
	return "", false
}

func attrStringSliceValueByKey(attrs []attribute.KeyValue, key attribute.Key) ([]string, bool) {
	for _, attr := range attrs {
		if attr.Key == key {
			if attr.Value.Type() != attribute.STRINGSLICE {
				return nil, false
			}
			return attr.Value.AsStringSlice(), true
		}
	}
	return nil, false
}

func nlbTLSConf(ports, tcpSSL, cert string) []gamekruiseiov1alpha1.NetworkConfParams {
	conf := []gamekruiseiov1alpha1.NetworkConfParams{
		{Name: NlbIdsConfigName, Value: "nlb-test"},
		{Name: PortProtocolsConfigName, Value: ports},
	}
	if tcpSSL != "" {
		conf = append(conf, gamekruiseiov1alpha1.NetworkConfParams{Name: TCPSSLConfigName, Value: tcpSSL})
	}
	if cert != "" {
		conf = append(conf, gamekruiseiov1alpha1.NetworkConfParams{Name: CertIdConfigName, Value: cert})
	}
	return conf
}

func TestNlbTLSConfig(t *testing.T) {
	for _, tt := range []struct{ name, ports, tcpSSL, cert string }{
		{"missing certificate", "7070/TCP", "true", ""},
		{"blank certificate", "7070/TCP", "true", "  "},
		{"invalid switch", "7070/TCP", "invalid", "cert"},
		{"no TCP ports", "9090/UDP", "true", "cert"},
		{"no ports", "", "true", "cert"},
		{"invalid port", "abc/TCP", "true", "cert"},
		{"reject listener protocol", "7070/TCPSSL", "true", "cert"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseNlbConfig(nlbTLSConf(tt.ports, tt.tcpSSL, tt.cert)); err == nil {
				t.Fatal("expected a parameter error")
			}
		})
	}
	if _, err := parseNlbConfig(nlbTLSConf("7070/TCP", "true", "cert")[1:]); err == nil {
		t.Fatal("expected an error when NlbIds is missing")
	}
	legacy, err := parseNlbConfig(nlbTLSConf("7070/TCP,8080,9090/UDP", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, switchValue := range []string{"", "false"} {
		disabled, err := parseNlbConfig(nlbTLSConf("7070/TCP,8080,9090/UDP", switchValue, "retained-cert"))
		if err != nil {
			t.Fatal(err)
		}
		if (disabled.tcpSSL == nil) != (switchValue == "") {
			t.Fatal("omitted TCPSSL and explicit false must remain distinguishable")
		}
		if ptr.Deref(disabled.tcpSSL, false) || util.GetHash(disabled.nlbConfig) != util.GetHash(legacy.nlbConfig) {
			t.Fatal("disabled TLS must ignore the retained certificate and use the legacy hash")
		}
	}
	tls, err := parseNlbConfig(nlbTLSConf("7070/TCP,8080,9090/UDP", "true", "cert"))
	if err != nil {
		t.Fatal(err)
	}
	if !ptr.Deref(tls.tcpSSL, false) || !reflect.DeepEqual(tls.protocols, legacy.protocols) {
		t.Fatal("TLS must retain the original Service transport protocols")
	}
	if util.GetHash(tls.nlbConfig) != util.GetHash(legacy.nlbConfig) {
		t.Fatal("TLS must not change the base config hash")
	}
	changed, err := parseNlbConfig(nlbTLSConf("7070/TCP,8080,9090/UDP", "true", "new-cert"))
	if err != nil {
		t.Fatal(err)
	}
	if util.GetHash(changed.nlbConfig) != util.GetHash(tls.nlbConfig) {
		t.Fatal("certificate change must not change the base config hash")
	}
}

func newNlbTLSTestPlugin() *NlbPlugin {
	return &NlbPlugin{
		minPort: 50001, maxPort: 50020,
		cache: make(map[string]portAllocated), podAllocate: make(map[string]string),
	}
}

func nlbTLSTestPod(name string, conf []gamekruiseiov1alpha1.NetworkConfParams) *corev1.Pod {
	data, _ := json.Marshal(conf)
	return &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Annotations: map[string]string{
			gamekruiseiov1alpha1.GameServerNetworkType:   NlbNetwork,
			gamekruiseiov1alpha1.GameServerNetworkConf:   string(data),
			gamekruiseiov1alpha1.GameServerNetworkStatus: `{"currentNetworkState":"Ready"}`,
		}},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "game", Image: "example.invalid/game:test"}}},
	}
}

func TestNlbTLSDynamicPortsAndRestart(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	plugin := newNlbTLSTestPlugin()
	conf := nlbTLSConf("7070/TCP,8080,9090/UDP,7071/TCP", "true", "cert")
	parsed, err := parseNlbConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[int32]bool)
	for _, name := range []string{"game-0", "game-1"} {
		pod := nlbTLSTestPod(name, conf)
		svc, err := plugin.consSvc(parsed, pod, c, ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("tcpssl:%d,tcpssl:%d,tcpssl:%d", svc.Spec.Ports[0].Port, svc.Spec.Ports[1].Port, svc.Spec.Ports[3].Port)
		if svc.Annotations[LBProtocolPortAnnotationKey] != want {
			t.Fatalf("TLS annotation = %q, want %q", svc.Annotations[LBProtocolPortAnnotationKey], want)
		}
		for i, port := range svc.Spec.Ports {
			if seen[port.Port] || port.Port < plugin.minPort || port.Port > plugin.maxPort {
				t.Fatalf("invalid or reused external port: %d", port.Port)
			}
			seen[port.Port] = true
			if port.Protocol != parsed.protocols[i] {
				t.Fatal("invalid Service transport protocol")
			}
		}
		svc.Labels[SlbIdLabelKey] = "nlb-test" // 实际集群中由 CCM 设置。
		if err := c.Create(ctx, svc); err != nil {
			t.Fatal(err)
		}
	}
	options := provideroptions.AlibabaCloudOptions{NLBOptions: provideroptions.NLBOptions{MinPort: 50001, MaxPort: 50020}}
	restarted := &NlbPlugin{}
	if err := restarted.Init(c, options, ctx); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"game-0", "game-1"} {
		old := &corev1.Service{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: "default", Name: name}, old); err != nil {
			t.Fatal(err)
		}
		rebuilt, err := restarted.consSvc(parsed, nlbTLSTestPod(name, conf), c, ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(old.Spec.Ports, rebuilt.Spec.Ports) || old.Annotations[LBProtocolPortAnnotationKey] != rebuilt.Annotations[LBProtocolPortAnnotationKey] {
			t.Fatal("restart must preserve ports and TLS mapping")
		}
	}
}

// 设置 KUBEBUILDER_ASSETS 后运行，通过真实 API Server 验证 Service 更新。
func TestNlbTLSAPIUpdates(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run API Server validation")
	}
	env := &envtest.Environment{}
	config, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	})
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c, err := client.NewWithWatch(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	plugin := newNlbTLSTestPlugin()
	pod := nlbTLSTestPod("game-0", nlbTLSConf("7070/TCP,8080/TCP,9090/UDP", "", ""))
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	pod.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}
	if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
		t.Fatal(err)
	}
	svc := &corev1.Service{}
	key := client.ObjectKeyFromObject(pod)
	if err := c.Get(ctx, key, svc); err != nil {
		t.Fatal(err)
	}
	ports, clusterIP, uid := append([]corev1.ServicePort(nil), svc.Spec.Ports...), svc.Spec.ClusterIP, svc.UID
	svc.Annotations["example.com/keep"] = "value"
	svc.Annotations[LBProtocolPortAnnotationKey] = "tcpssl:50000"
	svc.Annotations[LBCertIdAnnotationKey] = "manual-cert"
	svc.Labels["example.com/keep"] = "value"
	svc.Finalizers = []string{"example.com/keep"}
	if err := c.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	// 修改非 TLS 配置时必须保留存量手工 TLS 注解。
	legacyConf := append(nlbTLSConf("7070/TCP,8080/TCP,9090/UDP", "", ""), gamekruiseiov1alpha1.NetworkConfParams{Name: LBHealthCheckIntervalConfigName, Value: "20"})
	data, _ := json.Marshal(legacyConf)
	pod.Annotations[gamekruiseiov1alpha1.GameServerNetworkConf] = string(data)
	if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, svc); err != nil {
		t.Fatal(err)
	}
	if svc.Annotations[LBCertIdAnnotationKey] != "manual-cert" {
		t.Fatal("legacy manual TLS annotations were cleared")
	}
	// 模拟客户自研版本留下的注解和不同哈希；升级应沿用现有 Service 和端口。
	svc.Annotations[SlbConfigHashKey] = "customer-version-hash"
	svc.Annotations[LBProtocolPortAnnotationKey] = fmt.Sprintf("tcpssl:%d,tcpssl:%d", ports[0].Port, ports[1].Port)
	svc.Annotations[LBCertIdAnnotationKey] = "22293825-cn-hangzhou"
	if err := c.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ name, tcpSSL, cert string }{
		{"customer migration", "true", "22293825-cn-hangzhou"},
		{"enable", "true", "cert-one"},
		{"rotate", "true", "cert-two"},
		{"disable retaining certificate", "false", "cert-two"},
		{"enable again", "true", "cert-two"},
		{"omit switch preserves annotations", "", "cert-two"},
		{"explicit disable", "false", ""},
	} {
		t.Run(step.name, func(t *testing.T) {
			data, _ := json.Marshal(nlbTLSConf("7070/TCP,8080/TCP,9090/UDP", step.tcpSSL, step.cert))
			pod.Annotations[gamekruiseiov1alpha1.GameServerNetworkConf] = string(data)
			if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, key, svc); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ports, svc.Spec.Ports) || clusterIP != svc.Spec.ClusterIP || uid != svc.UID {
				t.Fatal("TLS update changed allocated Service fields")
			}
			if svc.Annotations["example.com/keep"] != "value" || svc.Labels["example.com/keep"] != "value" || len(svc.Finalizers) != 1 {
				t.Fatal("TLS update lost unrelated metadata")
			}
			if step.tcpSSL == "false" {
				for _, key := range []string{LBProtocolPortAnnotationKey, LBCertIdAnnotationKey} {
					if _, exists := svc.Annotations[key]; exists {
						t.Fatalf("TLS annotation %s was not cleared", key)
					}
				}
			} else {
				want := fmt.Sprintf("tcpssl:%d,tcpssl:%d", ports[0].Port, ports[1].Port)
				if svc.Annotations[LBProtocolPortAnnotationKey] != want || svc.Annotations[LBCertIdAnnotationKey] != step.cert {
					t.Fatal("TLS annotations do not reflect the updated config")
				}
			}
			if step.tcpSSL == "true" {
				// 即使配置哈希一致，也应修复注解与期望配置的差异。
				delete(svc.Annotations, LBCertIdAnnotationKey)
				if err := c.Update(ctx, svc); err != nil {
					t.Fatal(err)
				}
				if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
					t.Fatal(err)
				}
				if err := c.Get(ctx, key, svc); err != nil {
					t.Fatal(err)
				}
				if svc.Annotations[LBCertIdAnnotationKey] != step.cert {
					t.Fatal("certificate annotation drift was not repaired")
				}
			}
			rv := svc.ResourceVersion
			if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, key, svc); err != nil {
				t.Fatal(err)
			}
			if rv != svc.ResourceVersion {
				t.Fatal("unchanged config caused a redundant Service update")
			}
		})
	}
	t.Run("concurrent certificate update", func(t *testing.T) {
		data, _ := json.Marshal(nlbTLSConf("7070/TCP,8080/TCP,9090/UDP", "true", "older-cert"))
		pod.Annotations[gamekruiseiov1alpha1.GameServerNetworkConf] = string(data)
		var patchErr error
		wrapped := interceptor.NewClient(c, interceptor.Funcs{Update: func(ctx context.Context, underlying client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			// 在插件读取 Service 后、提交 Update 前，模拟另一请求已写入新证书。
			current := &corev1.Service{}
			if err := underlying.Get(ctx, key, current); err != nil {
				return err
			}
			current.Annotations[LBProtocolPortAnnotationKey] = fmt.Sprintf("tcpssl:%d,tcpssl:%d", ports[0].Port, ports[1].Port)
			current.Annotations[LBCertIdAnnotationKey] = "newer-cert"
			if err := underlying.Update(ctx, current); err != nil {
				return err
			}
			patchErr = underlying.Update(ctx, obj, opts...)
			return patchErr
		}})
		if _, err := plugin.OnPodUpdated(wrapped, pod, ctx); err == nil || !apierrors.IsConflict(patchErr) {
			t.Fatalf("expected a Service version conflict, plugin error: %v, patch error: %v", err, patchErr)
		}
		if err := c.Get(ctx, key, svc); err != nil {
			t.Fatal(err)
		}
		if svc.Annotations[LBCertIdAnnotationKey] != "newer-cert" || !reflect.DeepEqual(ports, svc.Spec.Ports) {
			t.Fatal("stale TLS request overwrote the newer certificate or changed Service ports")
		}

		// 下一次使用最新配置调谐时仍可正常更新，不增加插件内部重试。
		data, _ = json.Marshal(nlbTLSConf("7070/TCP,8080/TCP,9090/UDP", "true", "latest-cert"))
		pod.Annotations[gamekruiseiov1alpha1.GameServerNetworkConf] = string(data)
		if _, err := plugin.OnPodUpdated(c, pod, ctx); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, key, svc); err != nil {
			t.Fatal(err)
		}
		if svc.Annotations[LBCertIdAnnotationKey] != "latest-cert" {
			t.Fatal("TLS update did not recover after the version conflict")
		}
	})
}

func TestNlbTLSRotationAfterDisabledServiceRestart(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	initial := newNlbTLSTestPlugin()
	pod := nlbTLSTestPod("game-disabled", nlbTLSConf("7070/TCP", "true", "cert-one"))
	pod.Labels = map[string]string{gamekruiseiov1alpha1.GameServerNetworkDisabled: "true"}
	parsed, err := parseNlbConfig(nlbTLSConf("7070/TCP", "true", "cert-one"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := initial.consSvc(parsed, pod, c, ctx)
	if err != nil {
		t.Fatal(err)
	}
	originalPort := svc.Spec.Ports[0].Port
	// 已禁用网络的存量 Service 保留原端口和负载均衡注解。
	svc.Spec.Type = corev1.ServiceTypeClusterIP
	svc.Spec.LoadBalancerClass = nil
	svc.Labels[SlbIdLabelKey] = "nlb-test"
	if err := c.Create(ctx, svc); err != nil {
		t.Fatal(err)
	}
	restarted := &NlbPlugin{}
	if err := restarted.Init(c, provideroptions.AlibabaCloudOptions{NLBOptions: provideroptions.NLBOptions{MinPort: 50001, MaxPort: 50020}}, ctx); err != nil {
		t.Fatal(err)
	}
	if _, found := restarted.podAllocate["default/game-disabled"]; found {
		t.Fatal("expected disabled Service to be absent from the restored cache")
	}
	// 重启后新分配耗尽端口池；存量 Service 的 TLS 更新仍应使用 API 对象中的端口成功完成。
	if lb, _ := restarted.allocate(ctx, nlbTLSTestPod("other-game", nil), []string{"nlb-test"}, 20); lb == "" {
		t.Fatal("failed to fill port range")
	}
	data, _ := json.Marshal(nlbTLSConf("7070/TCP", "true", "cert-two"))
	pod.Annotations[gamekruiseiov1alpha1.GameServerNetworkConf] = string(data)
	if _, err := restarted.OnPodUpdated(c, pod, ctx); err != nil {
		t.Fatalf("certificate-only update unexpectedly needs free ports: %v", err)
	}
	got := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(pod), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Ports[0].Port != originalPort || got.Annotations[LBCertIdAnnotationKey] != "cert-two" {
		t.Fatal("certificate update did not preserve port")
	}
}

func TestNlbTLSCleanupIgnoresInvalidTLS(t *testing.T) {
	for _, tt := range []struct {
		name, fixed                                        string
		gssExists, gssDeleting, queryError, keepAllocation bool
	}{
		{name: "default Fixed"},
		{name: "Fixed false", fixed: "false"},
		{name: "Fixed true with active GSS", fixed: "true", gssExists: true, keepAllocation: true},
		{name: "Fixed true with missing GSS", fixed: "true"},
		{name: "Fixed true with deleting GSS", fixed: "true", gssExists: true, gssDeleting: true},
		{name: "Fixed true query failure", fixed: "true", queryError: true, keepAllocation: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			if err := gamekruiseiov1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			conf := nlbTLSConf("7070/TCP", "true", "") // 已存在的 Pod 带有错误 TLS 配置。
			if tt.fixed != "" {
				conf = append(conf, gamekruiseiov1alpha1.NetworkConfParams{Name: FixedConfigName, Value: tt.fixed})
			}
			pod := nlbTLSTestPod("game-0", conf)
			pod.Labels = map[string]string{gamekruiseiov1alpha1.GameServerOwnerGssKey: "game"}
			builder := fake.NewClientBuilder().WithScheme(scheme)
			if tt.gssExists {
				gss := &gamekruiseiov1alpha1.GameServerSet{ObjectMeta: metav1.ObjectMeta{Name: "game", Namespace: "default"}}
				if tt.gssDeleting {
					now := metav1.Now()
					gss.DeletionTimestamp = &now
					gss.Finalizers = []string{"test/hold"}
				}
				builder = builder.WithObjects(gss)
			}
			if tt.queryError {
				builder = builder.WithInterceptorFuncs(interceptor.Funcs{Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return fmt.Errorf("test query failure")
				}})
			}
			plugin := newNlbTLSTestPlugin()
			if lb, _ := plugin.allocate(ctx, pod, []string{"nlb-test"}, 1); lb == "" {
				t.Fatal("allocation failed")
			}
			err := plugin.OnPodDeleted(builder.Build(), pod, ctx)
			if (err != nil) != tt.queryError {
				t.Fatalf("cleanup error: %v", err)
			}
			_, retained := plugin.podAllocate["default/game-0"]
			if retained != tt.keepAllocation {
				t.Fatalf("allocation retained = %v, want %v", retained, tt.keepAllocation)
			}
		})
	}
}

func TestNlbTLSCreatePreservesLegacyValidation(t *testing.T) {
	conf := append(nlbTLSConf("7070/TCP", "", ""), gamekruiseiov1alpha1.NetworkConfParams{Name: LBHealthCheckFlagConfigName, Value: "invalid"})
	plugin := newNlbTLSTestPlugin()
	if _, err := plugin.OnPodAdded(nil, nlbTLSTestPod("legacy", conf), context.Background()); err != nil {
		t.Fatalf("CREATE unexpectedly tightened legacy health-check validation: %v", err)
	}
}

func TestNlbTLSCleanupPreservesHealthValidation(t *testing.T) {
	conf := append(nlbTLSConf("7070/TCP", "true", ""), gamekruiseiov1alpha1.NetworkConfParams{Name: LBHealthCheckFlagConfigName, Value: "invalid"})
	plugin := newNlbTLSTestPlugin()
	plugin.podAllocate["default/game-0"] = "nlb-test:50001"
	if err := plugin.OnPodDeleted(nil, nlbTLSTestPod("game-0", conf), context.Background()); err == nil {
		t.Fatal("legacy health validation was bypassed")
	}
	if _, ok := plugin.podAllocate["default/game-0"]; !ok {
		t.Fatal("rejected cleanup released allocation")
	}
}
