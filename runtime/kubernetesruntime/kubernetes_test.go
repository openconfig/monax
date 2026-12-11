// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package kubernetesruntime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/openconfig/monax"
	"google.golang.org/protobuf/proto"

	monaxpb "github.com/openconfig/monax/proto"
	runtimepb "github.com/openconfig/monax/runtime/kubernetesruntime/proto"
	anypb "google.golang.org/protobuf/types/known/anypb"
	kubernetesapps "k8s.io/api/apps/v1"
	kubernetescore "k8s.io/api/core/v1"
	kubernetesmeta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestApplyUniqueNameSuffix(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		nameSuffix     string
		deployment     *kubernetesapps.Deployment
		service        *kubernetescore.Service
		wantDeployment *kubernetesapps.Deployment
		wantService    *kubernetescore.Service
	}{
		"no suffix": {
			nameSuffix: "",
			deployment: &kubernetesapps.Deployment{
				ObjectMeta: kubernetesmeta.ObjectMeta{Name: "echo"},
			},
			service: &kubernetescore.Service{
				ObjectMeta: kubernetesmeta.ObjectMeta{Name: "echo-service"},
			},
			wantDeployment: &kubernetesapps.Deployment{
				ObjectMeta: kubernetesmeta.ObjectMeta{Name: "echo"},
			},
			wantService: &kubernetescore.Service{
				ObjectMeta: kubernetesmeta.ObjectMeta{Name: "echo-service"},
			},
		},
		"instance label added": {
			nameSuffix: "withLabel",
			deployment: &kubernetesapps.Deployment{
				ObjectMeta: kubernetesmeta.ObjectMeta{Name: "echo"},
			},
			service: &kubernetescore.Service{
				ObjectMeta: kubernetesmeta.ObjectMeta{Name: "echo-service"},
			},
			wantDeployment: &kubernetesapps.Deployment{
				ObjectMeta: kubernetesmeta.ObjectMeta{
					Name: "echo-withLabel",
					Labels: map[string]string{
						"app.kubernetes.io/instance": "echo-withLabel",
					},
				},
				Spec: kubernetesapps.DeploymentSpec{
					Selector: &kubernetesmeta.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/instance": "echo-withLabel",
						},
					},
					Template: kubernetescore.PodTemplateSpec{
						ObjectMeta: kubernetesmeta.ObjectMeta{
							Labels: map[string]string{
								"app.kubernetes.io/instance": "echo-withLabel",
							},
						},
					},
				},
			},
			wantService: &kubernetescore.Service{
				ObjectMeta: kubernetesmeta.ObjectMeta{
					Name: "echo-service-withLabel",
					Labels: map[string]string{
						"app.kubernetes.io/instance": "echo-service-withLabel",
					},
				},
				Spec: kubernetescore.ServiceSpec{
					Selector: map[string]string{
						"app.kubernetes.io/instance": "echo-service-withLabel",
					},
				},
			},
		},
		"applies suffix to deployment, service, env, envFrom and volumes": {
			nameSuffix: "run-123",
			deployment: &kubernetesapps.Deployment{
				ObjectMeta: kubernetesmeta.ObjectMeta{
					Name: "echo",
					Labels: map[string]string{
						"app.kubernetes.io/instance": "echo",
					},
				},
				Spec: kubernetesapps.DeploymentSpec{
					Selector: &kubernetesmeta.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/instance": "echo",
						},
					},
					Template: kubernetescore.PodTemplateSpec{
						ObjectMeta: kubernetesmeta.ObjectMeta{
							Labels: map[string]string{
								"app.kubernetes.io/instance": "echo",
							},
						},
						Spec: kubernetescore.PodSpec{
							Containers: []kubernetescore.Container{
								{
									Name: "app",
									Env: []kubernetescore.EnvVar{
										{
											Name: "MONAX_CONFIG",
											ValueFrom: &kubernetescore.EnvVarSource{
												ConfigMapKeyRef: &kubernetescore.ConfigMapKeySelector{
													LocalObjectReference: kubernetescore.LocalObjectReference{Name: "echo"},
													Key:                  "config.json",
												},
											},
										},
										{
											Name: "EXTERNAL_CONFIG",
											ValueFrom: &kubernetescore.EnvVarSource{
												ConfigMapKeyRef: &kubernetescore.ConfigMapKeySelector{
													LocalObjectReference: kubernetescore.LocalObjectReference{Name: "external-cm"},
													Key:                  "ext.json",
												},
											},
										},
									},
									EnvFrom: []kubernetescore.EnvFromSource{
										{
											ConfigMapRef: &kubernetescore.ConfigMapEnvSource{
												LocalObjectReference: kubernetescore.LocalObjectReference{Name: "echo"},
											},
										},
										{
											ConfigMapRef: &kubernetescore.ConfigMapEnvSource{
												LocalObjectReference: kubernetescore.LocalObjectReference{Name: "external-cm"},
											},
										},
									},
								},
							},
							Volumes: []kubernetescore.Volume{
								{
									Name: "config-vol",
									VolumeSource: kubernetescore.VolumeSource{
										ConfigMap: &kubernetescore.ConfigMapVolumeSource{
											LocalObjectReference: kubernetescore.LocalObjectReference{Name: "echo"},
										},
									},
								},
								{
									Name: "ext-vol",
									VolumeSource: kubernetescore.VolumeSource{
										ConfigMap: &kubernetescore.ConfigMapVolumeSource{
											LocalObjectReference: kubernetescore.LocalObjectReference{Name: "external-cm"},
										},
									},
								},
							},
						},
					},
				},
			},
			service: &kubernetescore.Service{
				ObjectMeta: kubernetesmeta.ObjectMeta{
					Name: "echo-service",
					Labels: map[string]string{
						"app.kubernetes.io/instance": "echo-service",
					},
				},
				Spec: kubernetescore.ServiceSpec{
					Selector: map[string]string{
						"app.kubernetes.io/instance": "echo-service",
					},
				},
			},
			wantDeployment: &kubernetesapps.Deployment{
				ObjectMeta: kubernetesmeta.ObjectMeta{
					Name: "echo-run-123",
					Labels: map[string]string{
						"app.kubernetes.io/instance": "echo-run-123",
					},
				},
				Spec: kubernetesapps.DeploymentSpec{
					Selector: &kubernetesmeta.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/instance": "echo-run-123",
						},
					},
					Template: kubernetescore.PodTemplateSpec{
						ObjectMeta: kubernetesmeta.ObjectMeta{
							Labels: map[string]string{
								"app.kubernetes.io/instance": "echo-run-123",
							},
						},
						Spec: kubernetescore.PodSpec{
							Containers: []kubernetescore.Container{
								{
									Name: "app-run-123",
									Env: []kubernetescore.EnvVar{
										{
											Name: "MONAX_CONFIG",
											ValueFrom: &kubernetescore.EnvVarSource{
												ConfigMapKeyRef: &kubernetescore.ConfigMapKeySelector{
													LocalObjectReference: kubernetescore.LocalObjectReference{Name: "echo-run-123"},
													Key:                  "config.json",
												},
											},
										},
										{
											Name: "EXTERNAL_CONFIG",
											ValueFrom: &kubernetescore.EnvVarSource{
												ConfigMapKeyRef: &kubernetescore.ConfigMapKeySelector{
													LocalObjectReference: kubernetescore.LocalObjectReference{Name: "external-cm"},
													Key:                  "ext.json",
												},
											},
										},
									},
									EnvFrom: []kubernetescore.EnvFromSource{
										{
											ConfigMapRef: &kubernetescore.ConfigMapEnvSource{
												LocalObjectReference: kubernetescore.LocalObjectReference{Name: "echo-run-123"},
											},
										},
										{
											ConfigMapRef: &kubernetescore.ConfigMapEnvSource{
												LocalObjectReference: kubernetescore.LocalObjectReference{Name: "external-cm"},
											},
										},
									},
								},
							},
							Volumes: []kubernetescore.Volume{
								{
									Name: "config-vol",
									VolumeSource: kubernetescore.VolumeSource{
										ConfigMap: &kubernetescore.ConfigMapVolumeSource{
											LocalObjectReference: kubernetescore.LocalObjectReference{Name: "echo-run-123"},
										},
									},
								},
								{
									Name: "ext-vol",
									VolumeSource: kubernetescore.VolumeSource{
										ConfigMap: &kubernetescore.ConfigMapVolumeSource{
											LocalObjectReference: kubernetescore.LocalObjectReference{Name: "external-cm"},
										},
									},
								},
							},
						},
					},
				},
			},
			wantService: &kubernetescore.Service{
				ObjectMeta: kubernetesmeta.ObjectMeta{
					Name: "echo-service-run-123",
					Labels: map[string]string{
						"app.kubernetes.io/instance": "echo-service-run-123",
					},
				},
				Spec: kubernetescore.ServiceSpec{
					Selector: map[string]string{
						"app.kubernetes.io/instance": "echo-service-run-123",
					},
				},
			},
		},
	}

	for name, test := range tests {
		test := test
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &kubernetesHandler{
				nameSuffix: test.nameSuffix,
			}
			handler.applyUniqueNameSuffix(test.deployment, test.service)

			if diff := cmp.Diff(test.wantDeployment, test.deployment); diff != "" {
				t.Errorf("applyUniqueNameSuffix: deployment diff (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.wantService, test.service); diff != "" {
				t.Errorf("applyUniqueNameSuffix: service diff (-want +got):\n%s", diff)
			}
		})
	}
}

type fakeRuntime struct {
	handler monax.Handler
}

func (r *fakeRuntime) Initialize(*monaxpb.RuntimeParameters) error { return nil }
func (r *fakeRuntime) Handler(string) monax.Handler                { return r.handler }

func TestInitialize(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	deploymentPath := filepath.Join(tmpDir, "deployment.yaml")
	if err := os.WriteFile(deploymentPath, []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: test-deploy\n"), 0644); err != nil {
		t.Fatalf("os.WriteFile(%q) failed: %v", deploymentPath, err)
	}
	servicePath := filepath.Join(tmpDir, "service.yaml")
	if err := os.WriteFile(servicePath, []byte("apiVersion: v1\nkind: Service\nmetadata:\n  name: test-svc\n"), 0644); err != nil {
		t.Fatalf("os.WriteFile(%q) failed: %v", servicePath, err)
	}

	params, err := anypb.New(runtimepb.KubernetesComponentParameters_builder{
		DeploymentPath: proto.String(`{{ local "dir" }}/deployment.yaml`),
		ServicePath:    proto.String(`{{ local "dir" }}/service.yaml`),
		Vars: map[string]string{
			"dir":     tmpDir,
			"backend": `{{ target "dep" }}`,
		},
	}.Build())
	if err != nil {
		t.Fatalf("anypb.New() failed: %v", err)
	}

	intf := monaxpb.Interface_builder{
		Grpc: monaxpb.Grpc_builder{
			ServiceName: proto.String("test.Service"),
		}.Build(),
	}.Build()

	cfg := &monax.Config{
		AbstractSUT: monaxpb.AbstractSut_builder{
			RequiredInterfaces: []*monaxpb.Interface{intf},
		}.Build(),
		Library: monaxpb.Library_builder{
			Components: []*monaxpb.Component{
				monaxpb.Component_builder{
					Id:                 proto.String("comp1"),
					Kind:               proto.String("kubernetes"),
					ProvidedInterfaces: []*monaxpb.Interface{intf},
					Parameters:         params,
				}.Build(),
			},
		}.Build(),
	}

	handler := newKubernetesHandler()
	if _, err := monax.New(context.Background(), cfg, func() (monax.Runtime, error) {
		return &fakeRuntime{handler: handler}, nil
	}); err != nil {
		t.Fatalf("monax.New() failed: %v", err)
	}
}
