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
	"fmt"
	"os"
	"os/user"
	"slices"
	"sort"
	"strings"
	"text/template"

	"golang.org/x/exp/maps"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	monaxNameKey = "MONAX_NAME"
)

var (
	errSubstituteVars = errors.New("substitute vars")
)

func init() {
	setEnv()
}

func setEnv() {
	// If the user set a value, even if it's empty, use it as is.
	if _, ok := os.LookupEnv(monaxNameKey); ok {
		return
	}

	// Otherwise, try to get the current username, with "sut" as a fallback.
	monaxName := func() string {
		if u, err := user.Current(); err == nil { // if NO error
			return u.Username
		}
		if u := os.Getenv("USER"); u != "" {
			return u
		}
		return "sut"
	}()
	os.Setenv(monaxNameKey, monaxName)
}

// ProcessVars replaces templated strings in the local map with the appropriate
// values from the global or local map or the appropriate dependency target.
// After the template values are substituted, any strings in the resulting
// values like '$VAR_NAME' or '${VAR_NAME}' will be replaced with the
// corresponding environment variable value. Note that environment variables
// cannot be used within the template expressions {{ ... }} themselves.
//
// Template key:
//
//	{{ global "KEY" }} - replace with value from global map
//	{{ local "KEY" }}  - replace with value from local map
//	{{ target "KEY" }} - replace with target address from component's
//	                     required_interfaces
func ProcessVars(global map[string]string, local map[string]string, component *Component) (map[string]string, error) {
	filledLocals := make(map[string]string, len(local))
	for key, value := range local {
		substitution, err := substituteVars(value, global, local, component)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errSubstituteVars, err)
		}
		filledLocals[key] = substitution
	}
	return filledLocals, nil
}

// ProcessProto replaces templated strings in the proto with the appropriate
// values from the global map, the proto's local 'vars' map, or the appropriate
// dependency target. After the template values are substituted, any strings in
// the resulting values like '$VAR_NAME' or '${VAR_NAME}' will be replaced with
// the corresponding environment variable value. Note that environment variables
// cannot be used within the template expressions {{ ... }} themselves.
// This operation is performed in-place on the proto message.
//
// If fields are specified, only those top-level fields (and any nested fields
// within them) are processed; otherwise, all fields in the proto are processed.
// This is to support proto validation during Initialize() before `target`
// templates can be resolved.
//
// Note: Only one map[string]string field named 'vars' is supported. Additional
// 'vars' fields will be ignored.
//
// Template key:
//   - {{ global "KEY" }} - replace with value from global map
//   - {{ local "KEY" }}  - replace with value from the proto's 'vars' map
//   - {{ target "KEY" }} - replace with target address from component's
//     required_interfaces
func ProcessProto(global map[string]string, m proto.Message, c *Component, fields ...string) error {
	for _, field := range fields {
		if m.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(field)) == nil {
			return fmt.Errorf("%w: component %v: unknown field %q", errSubstituteVars, c, field)
		}
	}

	localVars := findVars(m.ProtoReflect())

	var walkErr error
	walkStringFields(m.ProtoReflect(), func(val string, setVal func(string)) {
		if walkErr != nil {
			return
		}
		substitution, err := substituteVars(val, global, localVars, c)
		if err != nil {
			walkErr = fmt.Errorf("%w: component %v: %v", errSubstituteVars, c, err)
			return
		}
		setVal(substitution)
	}, fields...)
	return walkErr
}

func findVars(m protoreflect.Message) map[string]string {
	var vars map[string]string

	var search func(m protoreflect.Message) bool
	search = func(m protoreflect.Message) bool {
		found := false
		m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			// Is field "vars" a map, and has string key and string value?
			if fd.Name() == "vars" && fd.IsMap() && fd.MapKey().Kind() == protoreflect.StringKind && fd.MapValue().Kind() == protoreflect.StringKind {
				vars = make(map[string]string)
				mapVal := v.Map()
				mapVal.Range(func(k protoreflect.MapKey, val protoreflect.Value) bool {
					vars[k.String()] = val.String()
					return true
				})
				found = true
				return false // stop range
			}
			// `vars` should always be a map, so do not check repeated fields.
			if fd.Kind() == protoreflect.MessageKind && !fd.IsMap() && !fd.IsList() {
				if search(v.Message()) {
					found = true
					return false
				}
			}
			return true
		})
		return found
	}

	search(m)
	return vars
}

func substituteVars(value string, global map[string]string, local map[string]string, component *Component) (string, error) {
	res, err := substituteVarsInternal(value, global, local, component, make(map[string]bool))
	if err != nil {
		return "", err
	}
	return os.ExpandEnv(res), nil
}

func substituteVarsInternal(text string, global map[string]string, local map[string]string, component *Component, visited map[string]bool) (string, error) {
	if !strings.Contains(text, "{{") && !strings.Contains(text, "$") {
		return text, nil
	}

	funcMap := map[string]any{
		"global": func(key string) (string, error) {
			if global == nil {
				return "", fmt.Errorf("cannot fill global var %s because global vars are nil", key)
			}
			value, ok := global[key]
			if !ok {
				keys := maps.Keys(global)
				sort.Strings(keys)
				return "", fmt.Errorf("unknown global var %q: %v", key, keys)
			}
			return value, nil
		},
		"local": func(key string) (string, error) {
			value, ok := local[key]
			if !ok {
				keys := maps.Keys(local)
				sort.Strings(keys)
				return "", fmt.Errorf("unknown local var %q: %v", key, keys)
			}
			// Detect cyclic dependencies and substitute nested values.
			// Ex: "{{ local \"dir\" }}" where local["dir"] = "{{ local \"foo\" }}/sub"
			if visited[key] {
				return "", fmt.Errorf("cyclic dependency detected for local var %q", key)
			}
			visited[key] = true
			res, err := substituteVarsInternal(value, global, local, component, visited)
			delete(visited, key)
			return res, err
		},
		"target": func(key string) (string, error) {
			value, err := component.RequiredTarget(key)
			return string(value), err
		},
	}
	t, err := template.New(text).Funcs(funcMap).Parse(text)
	if err != nil {
		return "", fmt.Errorf("invalid template in string %q: %w", text, err)
	}
	var b strings.Builder
	if err = t.Execute(&b, nil); err != nil {
		return "", fmt.Errorf("invalid template in string %q: %w", text, err)
	}
	return b.String(), nil
}

// walkStringFields recursively traverses populated string fields in a proto message,
// calling fn for each string field with its current string value and a setter callback
// to mutate the field in-place.
func walkStringFields(m protoreflect.Message, fn func(val string, setVal func(string)), fields ...string) {
	var mutations []func()
	var walk func(m protoreflect.Message, filter []string)
	walk = func(m protoreflect.Message, filter []string) {
		m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			if len(filter) > 0 && !slices.Contains(filter, string(fd.Name())) {
				return true
			}
			switch {
			case fd.IsMap():
				mapValFD := fd.MapValue()
				v.Map().Range(func(key protoreflect.MapKey, value protoreflect.Value) bool {
					if mapValFD.Kind() == protoreflect.StringKind {
						fn(value.String(), func(s string) {
							mutations = append(mutations, func() {
								v.Map().Set(key, protoreflect.ValueOfString(s))
							})
						})
					} else if mapValFD.Kind() == protoreflect.MessageKind {
						walk(value.Message(), nil)
					}
					return true
				})
			case fd.IsList():
				list := v.List()
				for i := 0; i < list.Len(); i++ {
					if fd.Kind() == protoreflect.StringKind {
						fn(list.Get(i).String(), func(s string) {
							mutations = append(mutations, func() {
								list.Set(i, protoreflect.ValueOfString(s))
							})
						})
					} else if fd.Kind() == protoreflect.MessageKind {
						walk(list.Get(i).Message(), nil)
					}
				}
			case fd.Kind() == protoreflect.StringKind:
				fn(v.String(), func(s string) {
					mutations = append(mutations, func() {
						m.Set(fd, protoreflect.ValueOfString(s))
					})
				})
			case fd.Kind() == protoreflect.MessageKind:
				// This must be last because this is true for map fields as well but code will
				// panic if a map is treated like a message instead.
				walk(v.Message(), nil)
			}
			return true
		})
	}
	walk(m, fields)
	for _, mutate := range mutations {
		mutate()
	}
}
