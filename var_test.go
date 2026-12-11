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

package monax

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/testing/protocmp"

	monaxpb "github.com/openconfig/monax/proto"
	kubernetespb "github.com/openconfig/monax/runtime/kubernetesruntime/proto"
)

// Validate that findVars extracts the vars map from a proto message.
func TestFindVars(t *testing.T) {
	tests := []struct {
		name string
		msg  proto.Message
		want map[string]string
	}{
		{
			name: "kubernetes vars",
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("some/path/deployment.yaml"),
				Vars: map[string]string{
					"env":  "prod",
					"port": "8080",
				},
			}.Build(),
			want: map[string]string{
				"env":  "prod",
				"port": "8080",
			},
		},
		{
			name: "no vars",
			msg: monaxpb.Library_builder{
				Libraries: []string{"lib1.txtpb", "lib2.txtpb"},
			}.Build(),
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := findVars(tc.msg.ProtoReflect())
			if diff := cmp.Diff(tc.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("findVars() returned unexpected diff (-want +got):\n%s", diff)
			}
		})
	}
}

// Validate the entire ProcessProto() workflow happens as expected.
func TestProcessProto(t *testing.T) {
	t.Setenv("TEST_MONAX_ENV", "env_val")
	t.Setenv("TEST_MONAX_NESTED_ENV", "$TEST_MONAX_ENV")

	tests := []struct {
		name      string
		global    map[string]string
		msg       proto.Message
		component *Component
		fields    []string
		wantMsg   proto.Message
		wantErr   error
	}{
		{
			name: "success with global var",
			global: map[string]string{
				"gfoo": "global_val",
			},
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ global \"gfoo\" }}/deployment.yaml"),
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("global_val/deployment.yaml"),
			}.Build(),
		},
		{
			name:      "success with local var",
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ local \"foo\" }}/deployment.yaml"),
				ServicePath:    proto.String("svc.yaml"),
				Vars: map[string]string{
					"foo": "bar",
				},
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("bar/deployment.yaml"),
				ServicePath:    proto.String("svc.yaml"),
				Vars: map[string]string{
					"foo": "bar",
				},
			}.Build(),
		},
		{
			name:      "success with nested local var in vars",
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ local \"dir\" }}/deployment.yaml"),
				Vars: map[string]string{
					"foo": "bar",
					"dir": "{{ local \"foo\" }}/sub",
				},
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("bar/sub/deployment.yaml"),
				Vars: map[string]string{
					"foo": "bar",
					"dir": "bar/sub",
				},
			}.Build(),
		},
		{
			name: "success with target var",
			component: &Component{
				id: "comp1",
				requiredTargetByName: map[string]Target{
					"grpc": "localhost:50051",
				},
			},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ target \"grpc\" }}/deployment.yaml"),
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("localhost:50051/deployment.yaml"),
			}.Build(),
		},
		{
			name:      "success with env var",
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("path/$TEST_MONAX_ENV/deployment.yaml"),
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("path/env_val/deployment.yaml"),
			}.Build(),
		},
		{
			name:      "success with nested env var in local var",
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ local \"dir\" }}/deployment.yaml"),
				Vars: map[string]string{
					"foo": "$TEST_MONAX_NESTED_ENV",
					"dir": "{{ local \"foo\" }}/sub",
				},
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("$TEST_MONAX_ENV/sub/deployment.yaml"),
				Vars: map[string]string{
					"foo": "$TEST_MONAX_ENV",
					"dir": "$TEST_MONAX_ENV/sub",
				},
			}.Build(),
		},
		{
			name: "error unknown global var",
			global: map[string]string{
				"other": "val",
			},
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ global \"missing\" }}"),
			}.Build(),
			wantErr: errSubstituteVars,
		},
		{
			name:      "error unknown local var",
			global:    map[string]string{},
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ local \"nonexistent\" }}"),
			}.Build(),
			wantErr: errSubstituteVars,
		},
		{
			name:      "error unknown required target",
			global:    map[string]string{},
			component: &Component{id: "comp1"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ target \"missing_iface\" }}"),
			}.Build(),
			wantErr: errSubstituteVars,
		},
		{
			name:      "success with filtered fields skips vars with unresolved target",
			component: &Component{id: "comp1"},
			fields:    []string{"deployment_path", "service_path", "docker"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("{{ local \"dir\" }}/deployment.yaml"),
				ServicePath:    proto.String("{{ local \"dir\" }}/service.yaml"),
				Docker: kubernetespb.DockerBuildParameters_builder{
					ContextPath:    proto.String("{{ local \"dir\" }}/ctx"),
					DockerfilePath: proto.String("{{ local \"dir\" }}/Dockerfile"),
				}.Build(),
				Vars: map[string]string{
					"dir":     "manifests",
					"backend": "{{ target \"unstarted\" }}",
				},
			}.Build(),
			wantMsg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("manifests/deployment.yaml"),
				ServicePath:    proto.String("manifests/service.yaml"),
				Docker: kubernetespb.DockerBuildParameters_builder{
					ContextPath:    proto.String("manifests/ctx"),
					DockerfilePath: proto.String("manifests/Dockerfile"),
				}.Build(),
				Vars: map[string]string{
					"dir":     "manifests",
					"backend": "{{ target \"unstarted\" }}",
				},
			}.Build(),
		},
		{
			name:      "error unknown field",
			component: &Component{id: "comp1"},
			fields:    []string{"nonexistent_field"},
			msg: kubernetespb.KubernetesComponentParameters_builder{
				DeploymentPath: proto.String("deployment.yaml"),
			}.Build(),
			wantErr: errSubstituteVars,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ProcessProto(tc.global, tc.msg, tc.component, tc.fields...)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("ProcessProto() error = %v, want error wrapping %v", err, tc.wantErr)
			}
			if tc.wantErr == nil {
				if diff := cmp.Diff(tc.wantMsg, tc.msg, protocmp.Transform()); diff != "" {
					t.Errorf("ProcessProto() returned unexpected diff (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// Validate the ProcessVars() function on map variables.
func TestProcessVars(t *testing.T) {
	t.Setenv("TEST_MONAX_ENV", "env_val")
	t.Setenv("TEST_MONAX_NESTED_ENV", "$TEST_MONAX_ENV")

	tests := []struct {
		name      string
		global    map[string]string
		local     map[string]string
		component *Component
		want      map[string]string
		wantErr   error
	}{
		{
			name: "success with global var",
			global: map[string]string{
				"gfoo": "global_val",
			},
			local: map[string]string{
				"path": "{{ global \"gfoo\" }}/deployment.yaml",
			},
			component: &Component{id: "comp1"},
			want: map[string]string{
				"path": "global_val/deployment.yaml",
			},
		},
		{
			name: "success with local var",
			local: map[string]string{
				"path": "{{ local \"foo\" }}/svc.yaml",
				"foo":  "bar",
			},
			component: &Component{id: "comp1"},
			want: map[string]string{
				"path": "bar/svc.yaml",
				"foo":  "bar",
			},
		},
		{
			name: "success with nested local var",
			local: map[string]string{
				"path": "{{ local \"dir\" }}/svc.yaml",
				"dir":  "{{ local \"foo\" }}/sub",
				"foo":  "bar",
			},
			component: &Component{id: "comp1"},
			want: map[string]string{
				"path": "bar/sub/svc.yaml",
				"dir":  "bar/sub",
				"foo":  "bar",
			},
		},
		{
			name: "success with target var",
			local: map[string]string{
				"path": "{{ target \"grpc\" }}/deployment.yaml",
			},
			component: &Component{
				id: "comp1",
				requiredTargetByName: map[string]Target{
					"grpc": "localhost:50051",
				},
			},
			want: map[string]string{
				"path": "localhost:50051/deployment.yaml",
			},
		},
		{
			name: "success with env var",
			local: map[string]string{
				"path": "path/$TEST_MONAX_ENV/deployment.yaml",
			},
			component: &Component{id: "comp1"},
			want: map[string]string{
				"path": "path/env_val/deployment.yaml",
			},
		},
		{
			name: "success with nested env var in local var",
			local: map[string]string{
				"path": "{{ local \"dir\" }}/deployment.yaml",
				"dir":  "{{ local \"foo\" }}/sub",
				"foo":  "$TEST_MONAX_NESTED_ENV",
			},
			component: &Component{id: "comp1"},
			want: map[string]string{
				"path": "$TEST_MONAX_ENV/sub/deployment.yaml",
				"dir":  "$TEST_MONAX_ENV/sub",
				"foo":  "$TEST_MONAX_ENV",
			},
		},
		{
			name: "error unknown global var",
			global: map[string]string{
				"other": "val",
			},
			local: map[string]string{
				"path": "{{ global \"missing\" }}",
			},
			component: &Component{id: "comp1"},
			wantErr:   errSubstituteVars,
		},
		{
			name:   "error unknown local var",
			global: map[string]string{},
			local: map[string]string{
				"path": "{{ local \"nonexistent\" }}",
			},
			component: &Component{id: "comp1"},
			wantErr:   errSubstituteVars,
		},
		{
			name:   "error unknown required target",
			global: map[string]string{},
			local: map[string]string{
				"path": "{{ target \"missing_iface\" }}",
			},
			component: &Component{id: "comp1"},
			wantErr:   errSubstituteVars,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ProcessVars(tc.global, tc.local, tc.component)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("ProcessVars() error = %v, want error wrapping %v", err, tc.wantErr)
			}
			if tc.wantErr == nil {
				if diff := cmp.Diff(tc.want, got); diff != "" {
					t.Errorf("ProcessVars() returned unexpected diff (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// Validate that walkStringFields defers mutations until after Range iteration completes.
func TestWalkStringFields(t *testing.T) {
	msg := kubernetespb.KubernetesComponentParameters_builder{
		DeploymentPath: proto.String("orig_deploy"),
		ServicePath:    proto.String("orig_svc"),
		Vars: map[string]string{
			"k1": "v1",
			"k2": "v2",
		},
	}.Build()
	origSnapshot := proto.Clone(msg)

	walkStringFields(msg.ProtoReflect(), func(val string, setVal func(string)) {
		setVal(val + "_updated")
		if diff := cmp.Diff(origSnapshot, msg, protocmp.Transform()); diff != "" {
			t.Errorf("walkStringFields() mutated message during active traversal (-want +got):\n%s", diff)
		}
	})

	wantMsg := kubernetespb.KubernetesComponentParameters_builder{
		DeploymentPath: proto.String("orig_deploy_updated"),
		ServicePath:    proto.String("orig_svc_updated"),
		Vars: map[string]string{
			"k1": "v1_updated",
			"k2": "v2_updated",
		},
	}.Build()
	if diff := cmp.Diff(wantMsg, msg, protocmp.Transform()); diff != "" {
		t.Errorf("walkStringFields() returned unexpected diff after traversal (-want +got):\n%s", diff)
	}
}
