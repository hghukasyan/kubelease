/*
Copyright 2026 KubeLease Authors.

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

package template

import (
	"fmt"
	"strings"
)

// FieldError is a structured validation failure with a JSON field path.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// Errors is a deterministic list of field errors.
type Errors []FieldError

func (e Errors) Error() string {
	if len(e) == 0 {
		return ""
	}
	parts := make([]string, 0, len(e))
	for _, fe := range e {
		parts = append(parts, fe.Error())
	}
	return strings.Join(parts, "; ")
}

func (e Errors) Empty() bool { return len(e) == 0 }

func appendErr(errs Errors, field, msg string) Errors {
	return append(errs, FieldError{Field: field, Message: msg})
}

func fieldErrorf(field, format string, args ...any) FieldError {
	return FieldError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Reason maps a resolution error onto an EnvironmentLease condition reason.
func Reason(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not found"):
		return "TemplateNotFound"
	case strings.Contains(msg, "access"):
		return "TemplateAccessDenied"
	case strings.Contains(msg, "UID"):
		return "TemplateUIDMismatch"
	case strings.Contains(msg, "snapshot") && strings.Contains(msg, "size"):
		return "TemplateSnapshotTooLarge"
	case strings.Contains(msg, "override") || strings.Contains(msg, "not permitted"):
		return "OverrideRejected"
	default:
		return "TemplateInvalid"
	}
}
