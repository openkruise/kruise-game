package gameserver

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/go-logr/logr/testr"
	kruisePub "github.com/openkruise/kruise-api/apps/pub"
	kruiseV1alpha1 "github.com/openkruise/kruise-api/apps/v1alpha1"
	kruiseV1beta1 "github.com/openkruise/kruise-api/apps/v1beta1"
	gameKruiseV1alpha1 "github.com/openkruise/kruise-game/apis/v1alpha1"
	"github.com/openkruise/kruise-game/pkg/util"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var (
	scheme = runtime.NewScheme()
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(gameKruiseV1alpha1.AddToScheme(scheme))
	utilruntime.Must(kruiseV1beta1.AddToScheme(scheme))
	utilruntime.Must(kruiseV1alpha1.AddToScheme(scheme))
}

func TestSyncServiceQualities(t *testing.T) {
	up := intstr.FromInt(20)
	dp := intstr.FromInt(10)
	fakeProbeTime := metav1.Now()
	fakeActionTime := metav1.Now()
	tests := []struct {
		serviceQualities []gameKruiseV1alpha1.ServiceQuality
		podConditions    []corev1.PodCondition
		gs               *gameKruiseV1alpha1.GameServer
		spec             gameKruiseV1alpha1.GameServerSpec
		labels           map[string]string
		annotations      map[string]string
		newSqConditions  []gameKruiseV1alpha1.ServiceQualityCondition
	}{
		//case 0
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "healthy",
					Permanent: true,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								UpdatePriority: &up,
							},
						},
						{
							State: false,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								DeletionPriority: &dp,
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/healthy",
					Status:        corev1.ConditionTrue,
					LastProbeTime: fakeProbeTime,
				},
				{
					Type:          "otherA",
					Status:        corev1.ConditionFalse,
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: nil,
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{
				UpdatePriority: &up,
			},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name:                     "healthy",
					Status:                   string(corev1.ConditionTrue),
					LastProbeTime:            fakeProbeTime,
					LastActionTransitionTime: fakeActionTime,
				},
			},
		},
		// case 1
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "healthy",
					Permanent: true,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								UpdatePriority: &up,
							},
						},
						{
							State: false,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								DeletionPriority: &dp,
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/healthy",
					Status:        corev1.ConditionTrue,
					LastProbeTime: fakeProbeTime,
				},
				{
					Type:          "otherA",
					Status:        corev1.ConditionFalse,
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: []gameKruiseV1alpha1.ServiceQualityCondition{
						{
							Name:                     "healthy",
							Status:                   string(corev1.ConditionFalse),
							LastProbeTime:            fakeProbeTime,
							LastActionTransitionTime: fakeActionTime,
						},
					},
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name:                     "healthy",
					Status:                   string(corev1.ConditionTrue),
					LastProbeTime:            fakeProbeTime,
					LastActionTransitionTime: fakeActionTime,
				},
			},
		},
		// case 2
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "healthy",
					Permanent: true,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								UpdatePriority: &up,
							},
						},
						{
							State: false,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								DeletionPriority: &dp,
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "otherA",
					Status:        corev1.ConditionFalse,
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: nil,
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name: "healthy",
				},
			},
		},
		// case 3
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "healthy",
					Permanent: true,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								UpdatePriority: &up,
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/healthy",
					Status:        corev1.ConditionFalse,
					LastProbeTime: fakeProbeTime,
				},
				{
					Type:          "otherA",
					Status:        corev1.ConditionFalse,
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: nil,
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name:          "healthy",
					Status:        string(corev1.ConditionFalse),
					LastProbeTime: fakeProbeTime,
				},
			},
		},
		// case 4
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "healthy",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								UpdatePriority: &up,
							},
							Annotations: map[string]string{
								"case-4": "new",
							},
						},
						{
							State: false,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								DeletionPriority: &dp,
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/healthy",
					Status:        corev1.ConditionTrue,
					LastProbeTime: fakeProbeTime,
				},
				{
					Type:          "otherA",
					Status:        corev1.ConditionFalse,
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: []gameKruiseV1alpha1.ServiceQualityCondition{
						{
							Name:                     "healthy",
							Status:                   string(corev1.ConditionFalse),
							LastProbeTime:            fakeProbeTime,
							LastActionTransitionTime: fakeActionTime,
						},
					},
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{
				UpdatePriority: &up,
			},
			annotations: map[string]string{
				"case-4": "new",
			},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name:                     "healthy",
					Status:                   string(corev1.ConditionTrue),
					LastProbeTime:            fakeProbeTime,
					LastActionTransitionTime: fakeActionTime,
				},
			},
		},
		// case 5
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "multi-return",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State:  true,
							Result: "A",
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "A",
							},
						},
						{
							State:  true,
							Result: "B",
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "B",
							},
						},
						{
							State:  true,
							Result: "C",
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "C",
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/multi-return",
					Status:        corev1.ConditionTrue,
					Message:       "B",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: nil,
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{
				OpsState: "B",
			},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name:                     "multi-return",
					Result:                   "B",
					Status:                   string(corev1.ConditionTrue),
					LastProbeTime:            fakeProbeTime,
					LastActionTransitionTime: fakeActionTime,
				},
			},
		},
		// case 6
		{
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "multi-return",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State:  true,
							Result: "A",
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "A",
							},
						},
						{
							State:  true,
							Result: "B",
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "B",
							},
						},
						{
							State:  true,
							Result: "C",
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "C",
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/multi-return",
					Status:        corev1.ConditionTrue,
					Message:       "A",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec: gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: []gameKruiseV1alpha1.ServiceQualityCondition{
						{
							Name:                     "multi-return",
							Result:                   "B",
							Status:                   string(corev1.ConditionTrue),
							LastProbeTime:            fakeProbeTime,
							LastActionTransitionTime: fakeActionTime,
						},
					},
				},
			},
			spec: gameKruiseV1alpha1.GameServerSpec{
				OpsState: "A",
			},
			newSqConditions: []gameKruiseV1alpha1.ServiceQualityCondition{
				{
					Name:                     "multi-return",
					Result:                   "A",
					Status:                   string(corev1.ConditionTrue),
					LastProbeTime:            fakeProbeTime,
					LastActionTransitionTime: fakeActionTime,
				},
			},
		},
	}

	for i, test := range tests {
		actualNewSqConditions := syncServiceQualities(test.serviceQualities, test.podConditions, test.gs, nil)
		expectSpec := test.spec
		expectNewSqConditions := test.newSqConditions
		if !reflect.DeepEqual(test.gs.Spec, expectSpec) {
			t.Errorf("case %d: expect spec %v but got %v", i, expectSpec, test.gs.Spec)
		}
		if !reflect.DeepEqual(test.gs.GetLabels(), test.labels) {
			t.Errorf("case %d: expect labels %v but got %v", i, test.labels, test.gs.GetLabels())
		}
		if !reflect.DeepEqual(test.gs.GetAnnotations(), test.annotations) {
			t.Errorf("case %d: expect annotations %v but got %v", i, test.annotations, test.gs.GetAnnotations())
		}
		if len(actualNewSqConditions) != len(expectNewSqConditions) {
			t.Errorf("case %d: expect sq conditions len %v but got %v", i, len(expectNewSqConditions), len(actualNewSqConditions))
		}
		for _, expectNewSqCondition := range expectNewSqConditions {
			exist := false
			for _, actualNewSqCondition := range actualNewSqConditions {
				if actualNewSqCondition.Name == expectNewSqCondition.Name {
					exist = true
					if actualNewSqCondition.Status != expectNewSqCondition.Status {
						t.Errorf("case %d: expect sq condition status %v but got %v", i, expectNewSqCondition.Status, actualNewSqCondition.Status)
					}
					if actualNewSqCondition.LastProbeTime != expectNewSqCondition.LastProbeTime {
						t.Errorf("case %d: expect sq condition LastProbeTime %v but got %v", i, expectNewSqCondition.LastProbeTime, actualNewSqCondition.LastProbeTime)
					}
					if actualNewSqCondition.LastActionTransitionTime.IsZero() != expectNewSqCondition.LastActionTransitionTime.IsZero() {
						t.Errorf("case %d: expect sq condition LastActionTransitionTime IsZero %v but got %v", i, expectNewSqCondition.LastActionTransitionTime.IsZero(), actualNewSqCondition.LastActionTransitionTime.IsZero())
					}
					break
				}
			}
			if !exist {
				t.Errorf("case %d: expect sq condition %s exist, but actually not", i, expectNewSqCondition.Name)
			}
		}
	}
}

// TestSyncServiceQualities_WithTemplate tests template variable support in ServiceQualityAction
func TestSyncServiceQualities_WithTemplate(t *testing.T) {
	fakeProbeTime := metav1.Now()

	tests := []struct {
		name                   string
		serviceQualities       []gameKruiseV1alpha1.ServiceQuality
		podConditions          []corev1.PodCondition
		gs                     *gameKruiseV1alpha1.GameServer
		expectOpsState         gameKruiseV1alpha1.OpsState
		expectLabels           map[string]string
		expectAnnotations      map[string]string
		expectUpdatePriority   *intstr.IntOrString
		expectDeletionPriority *intstr.IntOrString
	}{
		{
			name: "template in annotations and labels",
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "player-count",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							Annotations: map[string]string{
								"player-count": "{{.Result}}",
								"info":         "players-{{.Result}}",
							},
							Labels: map[string]string{
								"count": "{{.Result}}",
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/player-count",
					Status:        corev1.ConditionTrue,
					Message:       "42",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec:   gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{},
			},
			expectAnnotations: map[string]string{
				"player-count": "42",
				"info":         "players-42",
			},
			expectLabels: map[string]string{
				"count": "42",
			},
		},
		{
			name: "template with conditional in OpsState",
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "health-check",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								OpsState: "{{if eq .Result \"0\"}}WaitToBeDeleted{{else}}None{{end}}",
							},
							Labels: map[string]string{
								"status": "{{if eq .Result \"0\"}}empty{{else}}active{{end}}",
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/health-check",
					Status:        corev1.ConditionTrue,
					Message:       "0",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec:   gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{},
			},
			expectOpsState: gameKruiseV1alpha1.WaitToDelete,
			expectLabels: map[string]string{
				"status": "empty",
			},
		},
		{
			name: "template with comparison gt",
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "load-check",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							Labels: map[string]string{
								"load-level": "{{if gt .Result \"80\"}}high{{else}}normal{{end}}",
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/load-check",
					Status:        corev1.ConditionTrue,
					Message:       "85",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec:   gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{},
			},
			expectLabels: map[string]string{
				"load-level": "high",
			},
		},
		{
			name: "template in UpdatePriority",
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "player-priority",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								// Template: player count as update priority
								UpdatePriority: func() *intstr.IntOrString {
									v := intstr.FromString("{{.Result}}")
									return &v
								}(),
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/player-priority",
					Status:        corev1.ConditionTrue,
					Message:       "75",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec:   gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{},
			},
			expectUpdatePriority: func() *intstr.IntOrString {
				v := intstr.FromInt(75)
				return &v
			}(),
		},
		{
			name: "template in DeletionPriority with formula",
			serviceQualities: []gameKruiseV1alpha1.ServiceQuality{
				{
					Name:      "player-based-deletion",
					Permanent: false,
					ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
						{
							State: true,
							GameServerSpec: gameKruiseV1alpha1.GameServerSpec{
								// Template: 0 players -> priority 1, else 100
								DeletionPriority: func() *intstr.IntOrString {
									v := intstr.FromString("{{if eq .Result \"0\"}}1{{else}}100{{end}}")
									return &v
								}(),
							},
						},
					},
				},
			},
			podConditions: []corev1.PodCondition{
				{
					Type:          "game.kruise.io/player-based-deletion",
					Status:        corev1.ConditionTrue,
					Message:       "0",
					LastProbeTime: fakeProbeTime,
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				Spec:   gameKruiseV1alpha1.GameServerSpec{},
				Status: gameKruiseV1alpha1.GameServerStatus{},
			},
			expectDeletionPriority: func() *intstr.IntOrString {
				v := intstr.FromInt(1)
				return &v
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			syncServiceQualities(tt.serviceQualities, tt.podConditions, tt.gs, nil)

			if tt.expectOpsState != "" && tt.gs.Spec.OpsState != tt.expectOpsState {
				t.Errorf("expect OpsState %v but got %v", tt.expectOpsState, tt.gs.Spec.OpsState)
			}

			for k, v := range tt.expectLabels {
				if tt.gs.GetLabels()[k] != v {
					t.Errorf("expect label %s=%v but got %v", k, v, tt.gs.GetLabels()[k])
				}
			}

			for k, v := range tt.expectAnnotations {
				if tt.gs.GetAnnotations()[k] != v {
					t.Errorf("expect annotation %s=%v but got %v", k, v, tt.gs.GetAnnotations()[k])
				}
			}

			if tt.expectUpdatePriority != nil {
				if tt.gs.Spec.UpdatePriority == nil {
					t.Errorf("expect UpdatePriority %v but got nil", tt.expectUpdatePriority)
				} else if tt.gs.Spec.UpdatePriority.String() != tt.expectUpdatePriority.String() {
					t.Errorf("expect UpdatePriority %v but got %v", tt.expectUpdatePriority, tt.gs.Spec.UpdatePriority)
				}
			}

			if tt.expectDeletionPriority != nil {
				if tt.gs.Spec.DeletionPriority == nil {
					t.Errorf("expect DeletionPriority %v but got nil", tt.expectDeletionPriority)
				} else if tt.gs.Spec.DeletionPriority.String() != tt.expectDeletionPriority.String() {
					t.Errorf("expect DeletionPriority %v but got %v", tt.expectDeletionPriority, tt.gs.Spec.DeletionPriority)
				}
			}
		})
	}
}

func TestSyncGsToPod(t *testing.T) {
	up := intstr.FromInt(20)
	dp := intstr.FromInt(10)
	tests := []struct {
		gs  *gameKruiseV1alpha1.GameServer
		pod *corev1.Pod
	}{
		{
			gs: &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
					},
					Annotations: map[string]string{
						"gs-sync/match-id": "xxx-xxx-xxx",
					},
				},
				Spec: gameKruiseV1alpha1.GameServerSpec{
					UpdatePriority:   &up,
					DeletionPriority: &dp,
					OpsState:         gameKruiseV1alpha1.WaitToDelete,
				},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodPending,
				},
			},
		},

		{
			gs: &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
						"gs-sync/pre-deleting":                   "false",
					},
					Annotations: map[string]string{
						"meaningless-key":  "meaningless-value",
						"gs-sync/match-id": "xxx-xxx-xxx",
					},
				},
				Spec: gameKruiseV1alpha1.GameServerSpec{
					UpdatePriority:   &up,
					DeletionPriority: &dp,
					OpsState:         gameKruiseV1alpha1.WaitToDelete,
				},
				Status: gameKruiseV1alpha1.GameServerStatus{
					CurrentState: gameKruiseV1alpha1.Creating,
				},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOpsStateKey:       string(gameKruiseV1alpha1.WaitToDelete),
						gameKruiseV1alpha1.GameServerDeletePriorityKey: dp.String(),
						gameKruiseV1alpha1.GameServerUpdatePriorityKey: up.String(),
						gameKruiseV1alpha1.GameServerStateKey:          string(gameKruiseV1alpha1.Creating),
						"gs-sync/pre-deleting":                         "false",
					},
					Annotations: map[string]string{
						"gs-sync/match-id": "xxx-xxx-xx2",
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodPending,
				},
			},
		},
	}

	for _, test := range tests {
		objs := []client.Object{test.gs, test.pod}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
		manager := &GameServerManager{
			client:     c,
			gameServer: test.gs,
			pod:        test.pod,
			logger:     testr.New(t),
		}

		if err := manager.SyncGsToPod(context.TODO(), nil); err != nil {
			t.Error(err)
		}

		pod := &corev1.Pod{}
		if err := manager.client.Get(context.TODO(), types.NamespacedName{
			Namespace: test.gs.Namespace,
			Name:      test.gs.Name,
		}, pod); err != nil {
			t.Error(err)
		}

		if pod.Labels[gameKruiseV1alpha1.GameServerOpsStateKey] != string(test.gs.Spec.OpsState) {
			t.Errorf("expect opsState is %s ,but actually is %s", string(test.gs.Spec.OpsState), pod.Labels[gameKruiseV1alpha1.GameServerOpsStateKey])
		}

		if pod.Labels[gameKruiseV1alpha1.GameServerUpdatePriorityKey] != test.gs.Spec.UpdatePriority.String() {
			t.Errorf("expect UpdatePriority is %s ,but actually is %s", test.gs.Spec.UpdatePriority.String(), pod.Labels[gameKruiseV1alpha1.GameServerUpdatePriorityKey])
		}

		if pod.Labels[gameKruiseV1alpha1.GameServerDeletePriorityKey] != test.gs.Spec.DeletionPriority.String() {
			t.Errorf("expect DeletionPriority is %s ,but actually is %s", test.gs.Spec.DeletionPriority.String(), pod.Labels[gameKruiseV1alpha1.GameServerDeletePriorityKey])
		}

		expectNetworkDisabled := strconv.FormatBool(ptr.Deref(test.gs.Spec.NetworkDisabled, false))
		if pod.Labels[gameKruiseV1alpha1.GameServerNetworkDisabled] != expectNetworkDisabled {
			t.Errorf("expect NetworkDisabled is %s ,but actually is %s", expectNetworkDisabled, pod.Labels[gameKruiseV1alpha1.GameServerNetworkDisabled])
		}

		for gsKey, gsValue := range test.gs.GetAnnotations() {
			if util.IsHasPrefixGsSyncToPod(gsKey) && pod.Annotations[gsKey] != gsValue {
				t.Errorf("expect gs annotation %s is %s ,but actually is %s", gsKey, gsValue, pod.Annotations[gsKey])
			}
		}
	}
}

func TestUpdatingContainersAnnotation(t *testing.T) {
	tests := []struct {
		name                     string
		gs                       *gameKruiseV1alpha1.GameServer
		pod                      *corev1.Pod
		gss                      *gameKruiseV1alpha1.GameServerSet
		expectPodAnnotation      string
		expectPodAnnotationExist bool
	}{
		{
			name: "PreUpdate state sets updating-containers on pod",
			gs: &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
					},
				},
				Spec: gameKruiseV1alpha1.GameServerSpec{},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						kruisePub.LifecycleStateKey: string(kruisePub.LifecycleStatePreparingUpdate),
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					Conditions: []corev1.PodCondition{
						{Type: corev1.PodReady, Status: corev1.ConditionTrue},
					},
					ContainerStatuses: []corev1.ContainerStatus{
						{Name: "app", Image: "v1.0"},
						{Name: "sidecar", Image: "v1.0"},
					},
				},
			},
			gss: &gameKruiseV1alpha1.GameServerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx",
				},
				Spec: gameKruiseV1alpha1.GameServerSetSpec{
					GameServerTemplate: gameKruiseV1alpha1.GameServerTemplate{
						PodTemplateSpec: corev1.PodTemplateSpec{
							Spec: corev1.PodSpec{
								Containers: []corev1.Container{
									{Name: "app", Image: "v2.0"},
									{Name: "sidecar", Image: "v1.0"},
								},
							},
						},
					},
				},
			},
			expectPodAnnotation:      "app",
			expectPodAnnotationExist: true,
		},
		{
			name: "Updating state keeps existing annotation unchanged",
			gs: &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
					},
				},
				Spec: gameKruiseV1alpha1.GameServerSpec{},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						kruisePub.LifecycleStateKey: string(kruisePub.LifecycleStateUpdating),
					},
					Annotations: map[string]string{
						gameKruiseV1alpha1.GameServerUpdatingContainersKey: "app",
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					Conditions: []corev1.PodCondition{
						{Type: corev1.PodReady, Status: corev1.ConditionTrue},
					},
					ContainerStatuses: []corev1.ContainerStatus{
						{Name: "app", Image: "v2.0"},
						{Name: "sidecar", Image: "v1.0"},
					},
				},
			},
			gss: &gameKruiseV1alpha1.GameServerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx",
				},
				Spec: gameKruiseV1alpha1.GameServerSetSpec{
					GameServerTemplate: gameKruiseV1alpha1.GameServerTemplate{
						PodTemplateSpec: corev1.PodTemplateSpec{
							Spec: corev1.PodSpec{
								Containers: []corev1.Container{
									{Name: "app", Image: "v2.0"},
									{Name: "sidecar", Image: "v1.0"},
								},
							},
						},
					},
				},
			},
			expectPodAnnotation:      "app",
			expectPodAnnotationExist: true,
		},
		{
			name: "non-PreUpdate state removes updating-containers from pod",
			gs: &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
					},
				},
				Spec: gameKruiseV1alpha1.GameServerSpec{},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Annotations: map[string]string{
						gameKruiseV1alpha1.GameServerUpdatingContainersKey: "app",
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					Conditions: []corev1.PodCondition{
						{Type: corev1.PodReady, Status: corev1.ConditionTrue},
					},
					ContainerStatuses: []corev1.ContainerStatus{
						{Name: "app", Image: "v2.0"},
						{Name: "sidecar", Image: "v1.0"},
					},
				},
			},
			gss: &gameKruiseV1alpha1.GameServerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx",
				},
				Spec: gameKruiseV1alpha1.GameServerSetSpec{
					GameServerTemplate: gameKruiseV1alpha1.GameServerTemplate{
						PodTemplateSpec: corev1.PodTemplateSpec{
							Spec: corev1.PodSpec{
								Containers: []corev1.Container{
									{Name: "app", Image: "v2.0"},
									{Name: "sidecar", Image: "v1.0"},
								},
							},
						},
					},
				},
			},
			expectPodAnnotation:      "",
			expectPodAnnotationExist: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			objs := []client.Object{test.gs, test.pod}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
			manager := &GameServerManager{
				client:     c,
				gameServer: test.gs,
				pod:        test.pod,
				logger:     testr.New(t),
			}

			if err := manager.SyncGsToPod(context.TODO(), test.gss); err != nil {
				t.Fatal(err)
			}

			pod := &corev1.Pod{}
			if err := c.Get(context.TODO(), types.NamespacedName{
				Namespace: test.pod.Namespace,
				Name:      test.pod.Name,
			}, pod); err != nil {
				t.Fatal(err)
			}

			val, exists := pod.Annotations[gameKruiseV1alpha1.GameServerUpdatingContainersKey]
			if exists != test.expectPodAnnotationExist {
				t.Errorf("expect annotation exists=%v, got exists=%v", test.expectPodAnnotationExist, exists)
			}
			if val != test.expectPodAnnotation {
				t.Errorf("expect annotation value=%q, got %q", test.expectPodAnnotation, val)
			}
		})
	}
}

func TestSyncNetworkStatus(t *testing.T) {
	fakeTime := metav1.Now()
	portInternal := intstr.FromInt(80)
	portExternal := intstr.FromInt(601)
	tests := []struct {
		gs              *gameKruiseV1alpha1.GameServer
		pod             *corev1.Pod
		gsNetworkStatus gameKruiseV1alpha1.NetworkStatus
	}{
		{
			gs: &gameKruiseV1alpha1.GameServer{
				Status: gameKruiseV1alpha1.GameServerStatus{
					NetworkStatus: gameKruiseV1alpha1.NetworkStatus{},
				},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{
						gameKruiseV1alpha1.GameServerNetworkType:     "xxx-type",
						gameKruiseV1alpha1.GameServerNetworkConf:     "[{\"name\":\"SlbIds\",\"value\":\"lb-2zev1w12n684h7ymjtpuo\"},{\"name\":\"PortProtocols\",\"value\":\"80\"},{\"name\":\"Fixed\",\"value\":\"true\"}]",
						gameKruiseV1alpha1.GameServerNetworkDisabled: "false",
						gameKruiseV1alpha1.GameServerNetworkStatus:   "{\"internalAddresses\":[{\"ip\":\"172.16.1.132\",\"ports\":[{\"name\":\"80\",\"protocol\":\"TCP\",\"port\":80}]}],\"externalAddresses\":[{\"ip\":\"47.99.47.99\",\"ports\":[{\"name\":\"80\",\"protocol\":\"TCP\",\"port\":601}]}],\"currentNetworkState\":\"Ready\",\"createTime\":null,\"lastTransitionTime\":null}",
					},
				},
			},
			gsNetworkStatus: gameKruiseV1alpha1.NetworkStatus{
				NetworkType:         "xxx-type",
				DesiredNetworkState: gameKruiseV1alpha1.NetworkReady,
				CreateTime:          fakeTime,
				LastTransitionTime:  fakeTime,
			},
		},

		{
			gs: &gameKruiseV1alpha1.GameServer{
				Status: gameKruiseV1alpha1.GameServerStatus{
					NetworkStatus: gameKruiseV1alpha1.NetworkStatus{
						NetworkType:         "xxx-type",
						DesiredNetworkState: gameKruiseV1alpha1.NetworkReady,
						CreateTime:          fakeTime,
						LastTransitionTime:  fakeTime,
					},
				},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{
						gameKruiseV1alpha1.GameServerNetworkType:     "xxx-type",
						gameKruiseV1alpha1.GameServerNetworkConf:     "[{\"name\":\"SlbIds\",\"value\":\"lb-2zev1w12n684h7ymjtpuo\"},{\"name\":\"PortProtocols\",\"value\":\"80\"},{\"name\":\"Fixed\",\"value\":\"true\"}]",
						gameKruiseV1alpha1.GameServerNetworkDisabled: "false",
						gameKruiseV1alpha1.GameServerNetworkStatus:   "{\"internalAddresses\":[{\"ip\":\"172.16.1.132\",\"ports\":[{\"name\":\"80\",\"protocol\":\"TCP\",\"port\":80}]}],\"externalAddresses\":[{\"ip\":\"47.99.47.99\",\"ports\":[{\"name\":\"80\",\"protocol\":\"TCP\",\"port\":601}]}],\"currentNetworkState\":\"Ready\",\"createTime\":null,\"lastTransitionTime\":null}",
					},
				},
			},
			gsNetworkStatus: gameKruiseV1alpha1.NetworkStatus{
				NetworkType:         "xxx-type",
				CurrentNetworkState: gameKruiseV1alpha1.NetworkReady,
				DesiredNetworkState: gameKruiseV1alpha1.NetworkReady,
				InternalAddresses: []gameKruiseV1alpha1.NetworkAddress{
					{
						IP: "172.16.1.132",
						Ports: []gameKruiseV1alpha1.NetworkPort{
							{
								Name:     "80",
								Protocol: "TCP",
								Port:     &portInternal,
							},
						},
					},
				},
				ExternalAddresses: []gameKruiseV1alpha1.NetworkAddress{
					{
						IP: "47.99.47.99",
						Ports: []gameKruiseV1alpha1.NetworkPort{
							{
								Name:     "80",
								Protocol: "TCP",
								Port:     &portExternal,
							},
						},
					},
				},
				CreateTime:         fakeTime,
				LastTransitionTime: fakeTime,
			},
		},

		{
			gs: &gameKruiseV1alpha1.GameServer{
				Status: gameKruiseV1alpha1.GameServerStatus{
					NetworkStatus: gameKruiseV1alpha1.NetworkStatus{
						NetworkType:         "xxx-type",
						DesiredNetworkState: gameKruiseV1alpha1.NetworkReady,
						CreateTime:          fakeTime,
						LastTransitionTime:  fakeTime,
					},
				},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{
						gameKruiseV1alpha1.GameServerNetworkType:     "xxx-type",
						gameKruiseV1alpha1.GameServerNetworkConf:     "[{\"name\":\"SlbIds\",\"value\":\"lb-2zev1w12n684h7ymjtpuo\"},{\"name\":\"PortProtocols\",\"value\":\"80\"},{\"name\":\"Fixed\",\"value\":\"true\"}]",
						gameKruiseV1alpha1.GameServerNetworkDisabled: "false",
						gameKruiseV1alpha1.GameServerNetworkStatus:   "{\"internalAddresses\":[{\"ip\":\"172.16.1.132\",\"ports\":[{\"name\":\"80\",\"protocol\":\"TCP\",\"port\":80}],\"portRange\":{}}],\"externalAddresses\":[{\"ip\":\"47.99.47.99\",\"ports\":[{\"name\":\"80\",\"protocol\":\"TCP\",\"port\":601}],\"portRange\":{}}],\"currentNetworkState\":\"Ready\",\"createTime\":null,\"lastTransitionTime\":null}"},
				},
			},
			gsNetworkStatus: gameKruiseV1alpha1.NetworkStatus{
				NetworkType:         "xxx-type",
				CurrentNetworkState: gameKruiseV1alpha1.NetworkReady,
				DesiredNetworkState: gameKruiseV1alpha1.NetworkReady,
				InternalAddresses: []gameKruiseV1alpha1.NetworkAddress{
					{
						IP: "172.16.1.132",
						Ports: []gameKruiseV1alpha1.NetworkPort{
							{
								Name:     "80",
								Protocol: "TCP",
								Port:     &portInternal,
							},
						},
						PortRange: &gameKruiseV1alpha1.NetworkPortRange{},
					},
				},
				ExternalAddresses: []gameKruiseV1alpha1.NetworkAddress{
					{
						IP: "47.99.47.99",
						Ports: []gameKruiseV1alpha1.NetworkPort{
							{
								Name:     "80",
								Protocol: "TCP",
								Port:     &portExternal,
							},
						},
						PortRange: &gameKruiseV1alpha1.NetworkPortRange{},
					},
				},
				CreateTime:         fakeTime,
				LastTransitionTime: fakeTime,
			},
		},
	}

	for _, test := range tests {
		objs := []client.Object{test.gs, test.pod}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
		manager := &GameServerManager{
			client:     c,
			gameServer: test.gs,
			pod:        test.pod,
			logger:     testr.New(t),
		}

		actual := manager.syncNetworkStatus()
		actual.CreateTime = fakeTime
		actual.LastTransitionTime = fakeTime
		if !reflect.DeepEqual(test.gsNetworkStatus, actual) {
			t.Errorf("expect gsNetworkStatus is %v ,but actually is %v", test.gsNetworkStatus, actual)
		}
	}
}

func TestSyncNetworkStatusTransitionTime(t *testing.T) {
	oldTime := metav1.NewTime(time.Now().Add(-2 * time.Hour))
	for _, tc := range []struct {
		name               string
		oldState, newState gameKruiseV1alpha1.NetworkState
	}{
		{name: "ready to not ready", oldState: gameKruiseV1alpha1.NetworkReady, newState: gameKruiseV1alpha1.NetworkNotReady},
		{name: "not ready to ready", oldState: gameKruiseV1alpha1.NetworkNotReady, newState: gameKruiseV1alpha1.NetworkReady},
		{name: "unchanged ready", oldState: gameKruiseV1alpha1.NetworkReady, newState: gameKruiseV1alpha1.NetworkReady},
		{name: "unchanged not ready", oldState: gameKruiseV1alpha1.NetworkNotReady, newState: gameKruiseV1alpha1.NetworkNotReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gs := &gameKruiseV1alpha1.GameServer{Status: gameKruiseV1alpha1.GameServerStatus{
				NetworkStatus: gameKruiseV1alpha1.NetworkStatus{
					NetworkType: "AlibabaCloud-Multi-NLBs", DesiredNetworkState: gameKruiseV1alpha1.NetworkReady,
					CurrentNetworkState: tc.oldState, CreateTime: oldTime, LastTransitionTime: oldTime,
				},
			}}
			data, err := json.Marshal(gameKruiseV1alpha1.NetworkStatus{CurrentNetworkState: tc.newState})
			if err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
				gameKruiseV1alpha1.GameServerNetworkType:   "AlibabaCloud-Multi-NLBs",
				gameKruiseV1alpha1.GameServerNetworkStatus: string(data),
			}}}
			manager := &GameServerManager{gameServer: gs, pod: pod, logger: testr.New(t)}
			before := time.Now()
			actual := manager.syncNetworkStatus()
			if actual.CurrentNetworkState != tc.newState || !actual.CreateTime.Equal(&oldTime) {
				t.Fatalf("unexpected network state or creation time: %+v", actual)
			}
			if tc.oldState == tc.newState {
				if !actual.LastTransitionTime.Equal(&oldTime) {
					t.Fatal("unchanged state must preserve transition time")
				}
			} else {
				if actual.LastTransitionTime.Before(&metav1.Time{Time: before}) || actual.LastTransitionTime.After(time.Now()) {
					t.Fatal("changed state must record the current transition time")
				}
				if tc.newState == gameKruiseV1alpha1.NetworkNotReady {
					gs.Status.NetworkStatus = actual
					if !manager.WaitOrNot() {
						t.Fatal("a new NotReady transition must reopen periodic checks even for an old GS")
					}
				}
			}
		})
	}
}

func TestSyncPodContainers(t *testing.T) {
	tests := []struct {
		gsContainers  []gameKruiseV1alpha1.GameServerContainer
		podContainers []corev1.Container
		newContainers []corev1.Container
	}{
		// case 0
		{
			gsContainers: nil,
			podContainers: []corev1.Container{
				{
					Name:  "A",
					Image: "A-v1",
				},
			},
			newContainers: nil,
		},

		// case 1
		{
			gsContainers: []gameKruiseV1alpha1.GameServerContainer{
				{
					Name:  "A",
					Image: "A-v2",
				},
			},
			podContainers: []corev1.Container{
				{
					Name:  "A",
					Image: "A-v1",
				},
				{
					Name:  "B",
					Image: "B-v1",
				},
			},
			newContainers: []corev1.Container{
				{
					Name:  "A",
					Image: "A-v2",
				},
			},
		},
	}

	for i, test := range tests {
		expect := test.newContainers
		manager := &GameServerManager{logger: testr.New(t)}
		actual := manager.syncPodContainers(test.gsContainers, test.podContainers)
		if !reflect.DeepEqual(expect, actual) {
			t.Errorf("case %d: expect newContainers %v, but actually got %v", i, expect, actual)
		}
	}
}

func TestSyncPodToGs(t *testing.T) {
	tests := []struct {
		gs       *gameKruiseV1alpha1.GameServer
		pod      *corev1.Pod
		gss      *gameKruiseV1alpha1.GameServerSet
		node     *corev1.Node
		gsStatus gameKruiseV1alpha1.GameServerStatus
	}{
		{
			gss: &gameKruiseV1alpha1.GameServerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx",
				},
				Spec: gameKruiseV1alpha1.GameServerSetSpec{
					GameServerTemplate: gameKruiseV1alpha1.GameServerTemplate{
						PodTemplateSpec: corev1.PodTemplateSpec{
							ObjectMeta: metav1.ObjectMeta{
								Labels: map[string]string{
									"key-0": "value-0",
								},
							},
						},
					},
				},
			},
			gs: &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
					},
				},
				Status: gameKruiseV1alpha1.GameServerStatus{
					CurrentState: gameKruiseV1alpha1.Creating,
				},
			},
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "xxx",
					Name:      "xxx-0",
					Labels: map[string]string{
						gameKruiseV1alpha1.GameServerOpsStateKey: string(gameKruiseV1alpha1.WaitToDelete),
						gameKruiseV1alpha1.GameServerStateKey:    string(gameKruiseV1alpha1.Ready),
					},
				},
				Spec: corev1.PodSpec{
					NodeName: "node-A",
				},
				Status: corev1.PodStatus{
					Conditions: []corev1.PodCondition{
						{
							Type:   "Ready",
							Status: "True",
						},
						{
							Type:   "PodScheduled",
							Status: "True",
						},
						{
							Type:   "ContainersReady",
							Status: "True",
						},
					},
				},
			},
			node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: "node-A",
				},
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{
						{
							Type:   "Ready",
							Status: "True",
						},
						{
							Type:   "PIDPressure",
							Status: "False",
						},
						{
							Type:   "SufficientIP",
							Status: "True",
						},
						{
							Type:   "RuntimeOffline",
							Status: "False",
						},
						{
							Type:   "DockerOffline",
							Status: "False",
						},
					},
				},
			},
			gsStatus: gameKruiseV1alpha1.GameServerStatus{
				Conditions: []gameKruiseV1alpha1.GameServerCondition{
					{
						Type:   "PodNormal",
						Status: "True",
					},
					{
						Type:   "NodeNormal",
						Status: "True",
					},
					{
						Type:   "PersistentVolumeNormal",
						Status: "True",
					},
				},
			},
		},
	}

	for i, test := range tests {
		objs := []client.Object{test.gs, test.pod, test.node, test.gss}
		c := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(objs...).WithStatusSubresource(objs...).Build()
		manager := &GameServerManager{
			client:     c,
			gameServer: test.gs,
			pod:        test.pod,
			logger:     testr.New(t),
		}

		if err := manager.SyncPodToGs(context.TODO(), test.gss); err != nil {
			t.Error(err)
		}

		gs := &gameKruiseV1alpha1.GameServer{}
		if err := manager.client.Get(context.TODO(), types.NamespacedName{
			Namespace: test.gs.Namespace,
			Name:      test.gs.Name,
		}, gs); err != nil {
			t.Error(err)
		}

		// gs metadata
		gsLabels := gs.GetLabels()
		for key, value := range test.gss.Spec.GameServerTemplate.GetLabels() {
			if gsLabels[key] != value {
				t.Errorf("case %d: expect label %s=%s exists on gs, but actually not", i, key, value)
			}
		}

		// gs nodeName label
		if test.pod.Spec.NodeName != "" {
			if gsLabels[gameKruiseV1alpha1.GameServerNodeNameKey] != test.pod.Spec.NodeName {
				t.Errorf("case %d: expect nodeName label %s=%s exists on gs, but actually %s", i, gameKruiseV1alpha1.GameServerNodeNameKey, test.pod.Spec.NodeName, gsLabels[gameKruiseV1alpha1.GameServerNodeNameKey])
			}
		}

		// gs status conditions
		if !isConditionsEqual(test.gsStatus.Conditions, gs.Status.Conditions) {
			t.Errorf("case %d: expect conditions is %v, but actually %v", i, test.gsStatus.Conditions, gs.Status.Conditions)
		}
	}
}

const testLifecycleBlockKey = "gs-sync/lifecycle-block"

var (
	testPreparingUpdateProbeTime = metav1.NewTime(time.Date(2026, 11, 28, 6, 25, 38, 0, time.UTC))
	testUpdatedProbeTime         = metav1.NewTime(time.Date(2026, 11, 28, 6, 26, 3, 0, time.UTC))
	testUpdatedActionTime        = metav1.NewTime(time.Date(2026, 11, 28, 6, 26, 18, 0, time.UTC))
)

// newIdleServiceQuality mirrors an idle probe whose results drive an in-place update lifecycle hook:
// PreparingUpdate releases the hook, Updated or a failed probe restores it.
func newIdleServiceQuality() gameKruiseV1alpha1.ServiceQuality {
	return gameKruiseV1alpha1.ServiceQuality{
		Name:      "idle",
		Permanent: false,
		ServiceQualityAction: []gameKruiseV1alpha1.ServiceQualityAction{
			{
				State:          false,
				GameServerSpec: gameKruiseV1alpha1.GameServerSpec{OpsState: gameKruiseV1alpha1.None},
				Labels:         map[string]string{testLifecycleBlockKey: "true"},
			},
			{State: true, Result: "PreparingDelete", Labels: map[string]string{testLifecycleBlockKey: "false"}},
			{State: true, Result: "PreparingUpdate", Labels: map[string]string{testLifecycleBlockKey: "false"}},
			{State: true, Result: "Updated", Labels: map[string]string{testLifecycleBlockKey: "true"}},
		},
	}
}

func newIdlePodCondition(status corev1.ConditionStatus, message string, probeTime metav1.Time) corev1.PodCondition {
	return corev1.PodCondition{
		Type:          corev1.PodConditionType(util.AddPrefixGameKruise("idle")),
		Status:        status,
		Message:       message,
		LastProbeTime: probeTime,
	}
}

func newIdleSqCondition(result string, probeTime, actionTime metav1.Time) gameKruiseV1alpha1.ServiceQualityCondition {
	return gameKruiseV1alpha1.ServiceQualityCondition{
		Name:                     "idle",
		Status:                   string(corev1.ConditionTrue),
		Result:                   result,
		LastProbeTime:            probeTime,
		LastTransitionTime:       actionTime,
		LastActionTransitionTime: actionTime,
	}
}

func TestSyncServiceQualitiesIgnoresStaleProbeCondition(t *testing.T) {
	tests := []struct {
		name            string
		podCondition    corev1.PodCondition
		recorded        gameKruiseV1alpha1.ServiceQualityCondition
		blocked         string
		expectBlocked   string
		expectStatus    string
		expectResult    string
		expectProbeTime metav1.Time
		expectNewAction bool
	}{
		{
			name:            "an older PreparingUpdate result does not release the hook restored by Updated",
			podCondition:    newIdlePodCondition(corev1.ConditionTrue, "PreparingUpdate", testPreparingUpdateProbeTime),
			recorded:        newIdleSqCondition("Updated", testUpdatedProbeTime, testUpdatedActionTime),
			blocked:         "true",
			expectBlocked:   "true",
			expectStatus:    string(corev1.ConditionTrue),
			expectResult:    "Updated",
			expectProbeTime: testUpdatedProbeTime,
		},
		{
			name:            "a newer Updated result restores the hook",
			podCondition:    newIdlePodCondition(corev1.ConditionTrue, "Updated", testUpdatedProbeTime),
			recorded:        newIdleSqCondition("PreparingUpdate", testPreparingUpdateProbeTime, testPreparingUpdateProbeTime),
			blocked:         "false",
			expectBlocked:   "true",
			expectStatus:    string(corev1.ConditionTrue),
			expectResult:    "Updated",
			expectProbeTime: testUpdatedProbeTime,
			expectNewAction: true,
		},
		{
			name:            "a result changed at the same probe time is not stale",
			podCondition:    newIdlePodCondition(corev1.ConditionTrue, "Updated", testUpdatedProbeTime),
			recorded:        newIdleSqCondition("PreparingUpdate", testUpdatedProbeTime, testPreparingUpdateProbeTime),
			blocked:         "false",
			expectBlocked:   "true",
			expectStatus:    string(corev1.ConditionTrue),
			expectResult:    "Updated",
			expectProbeTime: testUpdatedProbeTime,
			expectNewAction: true,
		},
		{
			name:            "a condition without probe time is never treated as stale",
			podCondition:    newIdlePodCondition(corev1.ConditionFalse, "", metav1.Time{}),
			recorded:        newIdleSqCondition("Updated", testUpdatedProbeTime, testUpdatedActionTime),
			blocked:         "false",
			expectBlocked:   "true",
			expectStatus:    string(corev1.ConditionFalse),
			expectResult:    "",
			expectProbeTime: metav1.Time{},
			expectNewAction: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gs := &gameKruiseV1alpha1.GameServer{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{testLifecycleBlockKey: test.blocked},
				},
				Status: gameKruiseV1alpha1.GameServerStatus{
					ServiceQualitiesCondition: []gameKruiseV1alpha1.ServiceQualityCondition{test.recorded},
				},
			}

			conditions := syncServiceQualities([]gameKruiseV1alpha1.ServiceQuality{newIdleServiceQuality()},
				[]corev1.PodCondition{test.podCondition}, gs, record.NewFakeRecorder(10))

			if got := gs.GetLabels()[testLifecycleBlockKey]; got != test.expectBlocked {
				t.Errorf("expect %s=%s, got %s", testLifecycleBlockKey, test.expectBlocked, got)
			}
			if len(conditions) != 1 {
				t.Fatalf("expect 1 service quality condition, got %d", len(conditions))
			}
			got := conditions[0]
			if got.Status != test.expectStatus || got.Result != test.expectResult || !got.LastProbeTime.Equal(&test.expectProbeTime) {
				t.Errorf("expect status %q result %q probe time %v, got %+v", test.expectStatus, test.expectResult, test.expectProbeTime, got)
			}
			newAction := !got.LastActionTransitionTime.Equal(&test.recorded.LastActionTransitionTime)
			if newAction != test.expectNewAction {
				t.Errorf("expect new action %v, got last action time %v (recorded %v)", test.expectNewAction, got.LastActionTransitionTime, test.recorded.LastActionTransitionTime)
			}
			if !test.expectNewAction && !reflect.DeepEqual(got, test.recorded) {
				t.Errorf("expect recorded condition kept as is, got %+v", got)
			}
		})
	}
}

type idleSyncFixture struct {
	client client.Client
	gss    *gameKruiseV1alpha1.GameServerSet
	pod    *corev1.Pod
	key    types.NamespacedName
}

func newIdleSyncFixture(t *testing.T, podCondition corev1.PodCondition, blocked string, recorded gameKruiseV1alpha1.ServiceQualityCondition) *idleSyncFixture {
	t.Helper()
	gss := &gameKruiseV1alpha1.GameServerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "xxx", Name: "xxx"},
		Spec: gameKruiseV1alpha1.GameServerSetSpec{
			ServiceQualities: []gameKruiseV1alpha1.ServiceQuality{newIdleServiceQuality()},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "xxx",
			Name:      "xxx-0",
			Labels:    map[string]string{gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx"},
		},
		Spec:   corev1.PodSpec{NodeName: "node-A"},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{podCondition}},
	}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-A"}}
	gs := &gameKruiseV1alpha1.GameServer{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "xxx",
			Name:      "xxx-0",
			Labels: map[string]string{
				gameKruiseV1alpha1.GameServerOwnerGssKey: "xxx",
				gameKruiseV1alpha1.GameServerNodeNameKey: "node-A",
				testLifecycleBlockKey:                    blocked,
			},
			Annotations: map[string]string{
				gameKruiseV1alpha1.GsTemplateMetadataHashKey: util.GetGsTemplateMetadataHash(gss),
			},
		},
		Status: gameKruiseV1alpha1.GameServerStatus{
			ServiceQualitiesCondition: []gameKruiseV1alpha1.ServiceQualityCondition{recorded},
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(gs, pod, node, gss).WithStatusSubresource(gs).Build()
	return &idleSyncFixture{
		client: c,
		gss:    gss,
		pod:    pod,
		key:    types.NamespacedName{Namespace: "xxx", Name: "xxx-0"},
	}
}

func (f *idleSyncFixture) getGameServer(t *testing.T) *gameKruiseV1alpha1.GameServer {
	t.Helper()
	gs := &gameKruiseV1alpha1.GameServer{}
	if err := f.client.Get(context.TODO(), f.key, gs); err != nil {
		t.Fatal(err)
	}
	return gs
}

func (f *idleSyncFixture) syncPodToGs(t *testing.T, gs *gameKruiseV1alpha1.GameServer) error {
	t.Helper()
	manager := &GameServerManager{
		client:        f.client,
		gameServer:    gs,
		pod:           f.pod.DeepCopy(),
		eventRecorder: record.NewFakeRecorder(100),
		logger:        testr.New(t),
	}
	return manager.SyncPodToGs(context.TODO(), f.gss)
}

// TestSyncPodToGsRejectsOutdatedGameServer reproduces a lost update: after a newer write released the
// hook again, a reconcile based on an outdated GameServer copy must not write its older service
// quality result back, otherwise the action restoring the hook never runs again.
func TestSyncPodToGsRejectsOutdatedGameServer(t *testing.T) {
	ctx := context.TODO()
	f := newIdleSyncFixture(t,
		newIdlePodCondition(corev1.ConditionTrue, "Updated", testUpdatedProbeTime),
		"true",
		newIdleSqCondition("Updated", testUpdatedProbeTime, testUpdatedActionTime))

	// The cache still holds the version written when Updated restored the hook.
	outdated := f.getGameServer(t)

	// A newer write released the hook again and recorded PreparingUpdate.
	latest := f.getGameServer(t)
	released := latest.DeepCopy()
	released.Labels[testLifecycleBlockKey] = "false"
	if err := f.client.Patch(ctx, released, client.MergeFrom(latest)); err != nil {
		t.Fatal(err)
	}
	releasedStatus := released.DeepCopy()
	releasedStatus.Status.ServiceQualitiesCondition = []gameKruiseV1alpha1.ServiceQualityCondition{
		newIdleSqCondition("PreparingUpdate", testPreparingUpdateProbeTime, metav1.NewTime(testUpdatedActionTime.Add(3*time.Second))),
	}
	if err := f.client.Status().Patch(ctx, releasedStatus, client.MergeFrom(released)); err != nil {
		t.Fatal(err)
	}

	if err := f.syncPodToGs(t, outdated); !apierrors.IsConflict(err) {
		t.Fatalf("expect conflict when syncing an outdated GameServer, got %v", err)
	}
	if got := f.getGameServer(t).Status.ServiceQualitiesCondition; len(got) != 1 || got[0].Result != "PreparingUpdate" {
		t.Fatalf("outdated GameServer overwrote the newer service quality result: %+v", got)
	}

	// Retrying with the latest GameServer runs the Updated action again and restores the hook.
	if err := f.syncPodToGs(t, f.getGameServer(t)); err != nil {
		t.Fatal(err)
	}
	gs := f.getGameServer(t)
	if got := gs.Labels[testLifecycleBlockKey]; got != "true" {
		t.Errorf("expect %s=true after retry, got %s", testLifecycleBlockKey, got)
	}
	if got := gs.Status.ServiceQualitiesCondition; len(got) != 1 || got[0].Result != "Updated" {
		t.Errorf("expect idle result Updated after retry, got %+v", got)
	}
}

// TestSyncPodToGsIgnoresStalePodCondition covers a Pod read from a lagging informer cache: its older
// PreparingUpdate result must not release the hook that a newer Updated result already restored.
func TestSyncPodToGsIgnoresStalePodCondition(t *testing.T) {
	recorded := newIdleSqCondition("Updated", testUpdatedProbeTime, testUpdatedActionTime)
	f := newIdleSyncFixture(t,
		newIdlePodCondition(corev1.ConditionTrue, "PreparingUpdate", testPreparingUpdateProbeTime),
		"true",
		recorded)

	if err := f.syncPodToGs(t, f.getGameServer(t)); err != nil {
		t.Fatal(err)
	}

	gs := f.getGameServer(t)
	if got := gs.Labels[testLifecycleBlockKey]; got != "true" {
		t.Errorf("stale PreparingUpdate released the hook: %s=%s", testLifecycleBlockKey, got)
	}
	got := gs.Status.ServiceQualitiesCondition
	if len(got) != 1 || got[0].Result != "Updated" || !got[0].LastProbeTime.Equal(&recorded.LastProbeTime) ||
		!got[0].LastActionTransitionTime.Equal(&recorded.LastActionTransitionTime) {
		t.Errorf("expect recorded idle condition kept, got %+v", got)
	}
}
