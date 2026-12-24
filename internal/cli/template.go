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

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	platformv1alpha1 "github.com/hghukasyan/kubelease/api/v1alpha1"
	"github.com/hghukasyan/kubelease/internal/template"
)

func printValidateResult(result validateResult, format string) error {
	if format != outputJSON {
		enc, err := yaml.Marshal(result)
		if err != nil {
			return err
		}
		_, _ = os.Stdout.Write(enc)
		return nil
	}
	enc, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	_, _ = os.Stdout.Write(enc)
	_, _ = os.Stdout.Write([]byte("\n"))
	return nil
}

func newTemplateCommand(gf *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "template",
		Short: "Inspect and validate EnvironmentTemplates",
	}
	cmd.AddCommand(newTemplateListCommand(gf))
	cmd.AddCommand(newTemplateGetCommand(gf))
	cmd.AddCommand(newTemplateValidateCommand(gf))
	return cmd
}

func newTemplateListCommand(gf *GlobalFlags) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List EnvironmentTemplates",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := newClient(gf)
			if err != nil {
				return err
			}
			return runTemplateList(cmd.Context(), c, gf)
		},
	}
}

func newTemplateGetCommand(gf *GlobalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "get NAME",
		Short: "Get EnvironmentTemplate details",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newClient(gf)
			if err != nil {
				return err
			}
			return runTemplateGet(cmd.Context(), c, gf, args[0])
		},
	}
}

func newTemplateValidateCommand(gf *GlobalFlags) *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "validate -f FILE",
		Short: "Validate an EnvironmentTemplate manifest without creating it",
		Long: `Validate an EnvironmentTemplate YAML file locally.

The command never creates or modifies cluster resources.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("-f/--filename is required")
			}
			return runTemplateValidate(file, gf)
		},
	}
	cmd.Flags().StringVarP(&file, "filename", "f", "", "EnvironmentTemplate YAML file")
	return cmd
}

func runTemplateList(ctx context.Context, c client.Client, gf *GlobalFlags) error {
	list := &platformv1alpha1.EnvironmentTemplateList{}
	if err := c.List(ctx, list); err != nil {
		return fmt.Errorf("list EnvironmentTemplates: %w", err)
	}
	if isMachineOutput(gf.Output) {
		return printObject(list, gf.Output)
	}
	if len(list.Items) == 0 {
		_, _ = fmt.Fprintln(os.Stdout, "No EnvironmentTemplates found.")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tTTL\tMAXTTL\tPOLICY")
	for i := range list.Items {
		item := &list.Items[i]
		ttl, maxTTL, policy := "-", "-", "-"
		if item.Spec.TTL != nil {
			ttl = item.Spec.TTL.Duration.String()
		}
		if item.Spec.MaxTTL != nil {
			maxTTL = item.Spec.MaxTTL.Duration.String()
		}
		if item.Spec.PolicyRef != nil && item.Spec.PolicyRef.Name != "" {
			policy = item.Spec.PolicyRef.Name
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", item.Name, ttl, maxTTL, policy)
	}
	return w.Flush()
}

func runTemplateGet(ctx context.Context, c client.Client, gf *GlobalFlags, name string) error {
	tmpl := &platformv1alpha1.EnvironmentTemplate{}
	if err := c.Get(ctx, types.NamespacedName{Name: name}, tmpl); err != nil {
		return err
	}
	if isMachineOutput(gf.Output) {
		return printObject(tmpl, gf.Output)
	}
	fmt.Printf("Name:        %s\n", tmpl.Name)
	fmt.Printf("UID:         %s\n", tmpl.UID)
	fmt.Printf("Generation:  %d\n", tmpl.Generation)
	if tmpl.Spec.TTL != nil {
		fmt.Printf("TTL:         %s\n", tmpl.Spec.TTL.Duration)
	}
	if tmpl.Spec.MaxTTL != nil {
		fmt.Printf("MaxTTL:      %s\n", tmpl.Spec.MaxTTL.Duration)
	}
	if tmpl.Spec.IdleTTL != nil {
		fmt.Printf("IdleTTL:     %s\n", tmpl.Spec.IdleTTL.Duration)
	}
	if tmpl.Spec.PolicyRef != nil {
		fmt.Printf("Policy:      %s\n", tmpl.Spec.PolicyRef.Name)
	}
	if tmpl.Spec.Namespace.GenerateName != "" {
		fmt.Printf("Generate:    %s\n", tmpl.Spec.Namespace.GenerateName)
	}
	if tmpl.Spec.NetworkPolicy != nil && tmpl.Spec.NetworkPolicy.DefaultDeny != nil {
		fmt.Printf("DefaultDeny: %v\n", *tmpl.Spec.NetworkPolicy.DefaultDeny)
	}
	if tmpl.Spec.Access != nil && tmpl.Spec.Access.Mode != "" {
		fmt.Printf("Access:      %s\n", tmpl.Spec.Access.Mode)
	}
	return nil
}

type validateResult struct {
	Valid  bool     `json:"valid"`
	Name   string   `json:"name,omitempty"`
	Errors []string `json:"errors,omitempty"`
}

func runTemplateValidate(path string, gf *GlobalFlags) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	tmpl, err := decodeTemplate(raw)
	if err != nil {
		return err
	}
	result := validateResult{Name: tmpl.Name, Valid: true}
	if vErr := template.ValidateTemplate(tmpl); vErr != nil {
		result.Valid = false
		result.Errors = []string{vErr.Error()}
	}
	if gf != nil && isMachineOutput(gf.Output) {
		if err := printValidateResult(result, gf.Output); err != nil {
			return err
		}
		if !result.Valid {
			return fmt.Errorf("validation failed")
		}
		return nil
	}
	if result.Valid {
		fmt.Printf("EnvironmentTemplate/%s is valid\n", tmpl.Name)
		return nil
	}
	fmt.Printf("EnvironmentTemplate/%s is invalid: %s\n", tmpl.Name, result.Errors[0])
	return fmt.Errorf("validation failed")
}

func bytesIndexDoc(raw []byte) int {
	sep := []byte("\n---")
	return bytes.Index(raw, sep)
}

func decodeTemplate(raw []byte) (*platformv1alpha1.EnvironmentTemplate, error) {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(platformv1alpha1.AddToScheme(scheme))
	decoder := serializer.NewCodecFactory(scheme).UniversalDeserializer()
	if i := bytesIndexDoc(raw); i >= 0 {
		raw = raw[:i]
	}
	obj, _, err := decoder.Decode(raw, nil, nil)
	if err != nil {
		// Fall back to YAML unmarshal for files that omit apiVersion quirks.
		tmpl := &platformv1alpha1.EnvironmentTemplate{}
		if yErr := yaml.Unmarshal(raw, tmpl); yErr != nil {
			return nil, fmt.Errorf("decode EnvironmentTemplate: %w", err)
		}
		return tmpl, nil
	}
	tmpl, ok := obj.(*platformv1alpha1.EnvironmentTemplate)
	if !ok {
		return nil, fmt.Errorf("file is not an EnvironmentTemplate")
	}
	return tmpl, nil
}
