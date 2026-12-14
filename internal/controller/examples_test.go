package controller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestExampleEnvironmentsAreValid(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "examples", "environments", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no example environments found")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
			obj := &unstructured.Unstructured{}
			if err := decoder.Decode(&obj.Object); err != nil {
				t.Fatal(err)
			}
			if err := decoder.Decode(&map[string]any{}); !errors.Is(err, io.EOF) {
				t.Fatalf("%s must hold exactly one manifest", path)
			}
			// Every example is named alice, which other tests also create in the shared API server.
			obj.SetName("example-" + strings.TrimSuffix(filepath.Base(path), ".yaml"))
			// Unstructured keeps unknown fields, so strict validation rejects a renamed or misspelled spec field.
			err = k8sClient.Create(context.Background(), obj, client.DryRunAll, client.FieldValidation("Strict"))
			if err != nil {
				t.Fatalf("API server rejected %s: %v", path, err)
			}
		})
	}
}
