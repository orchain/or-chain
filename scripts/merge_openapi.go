//go:build ignore

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type swaggerSpec struct {
	ID       string                       `json:"id,omitempty"`
	Consumes []string                     `json:"consumes,omitempty"`
	Produces []string                     `json:"produces,omitempty"`
	Swagger  string                       `json:"swagger"`
	Info     map[string]any               `json:"info"`
	Paths    map[string]json.RawMessage   `json:"paths"`
	Defs     map[string]json.RawMessage   `json:"definitions"`
	Tags     []map[string]json.RawMessage `json:"tags,omitempty"`
}

func main() {
	if len(os.Args) != 3 {
		_, _ = fmt.Fprintln(os.Stderr, "usage: go run ./scripts/merge_openapi.go <generated-swagger-dir> <output-openapi-json>")
		os.Exit(2)
	}

	generatedDir := os.Args[1]
	outputFile := os.Args[2]

	// 生成器会按 proto 文件输出多个 swagger.json；这里合并为节点 Swagger 控制台读取的单一文件。
	files, err := collectSwaggerFiles(generatedDir)
	if err != nil {
		fail("collect swagger files: %v", err)
	}
	if len(files) == 0 {
		fail("no swagger files found under %s", generatedDir)
	}
	sort.Strings(files)

	merged := swaggerSpec{
		ID:       "orchain",
		Consumes: []string{"application/json"},
		Produces: []string{"application/json"},
		Swagger:  "2.0",
		Info: map[string]any{
			"description": "Origins Chain REST API",
			"title":       "HTTP API Console",
			"contact": map[string]any{
				"name": "Origins",
			},
			"version": "version not set",
		},
		Paths: map[string]json.RawMessage{},
		Defs:  map[string]json.RawMessage{},
		Tags:  []map[string]json.RawMessage{},
	}
	seenTags := map[string]struct{}{}

	for _, file := range files {
		var spec swaggerSpec
		content, err := os.ReadFile(file)
		if err != nil {
			fail("read %s: %v", file, err)
		}
		if err := json.Unmarshal(content, &spec); err != nil {
			fail("decode %s: %v", file, err)
		}

		// 同一路径或同一定义被重复生成时必须完全一致，否则说明 proto 生成结果已经冲突。
		mergeRawMap("path", merged.Paths, spec.Paths, file)
		mergeRawMap("definition", merged.Defs, spec.Defs, file)
		for _, tag := range spec.Tags {
			name := string(tag["name"])
			if _, ok := seenTags[name]; ok {
				continue
			}
			seenTags[name] = struct{}{}
			merged.Tags = append(merged.Tags, tag)
		}
	}

	encoded, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		fail("encode merged openapi: %v", err)
	}
	encoded = append(encoded, '\n')

	if err := os.MkdirAll(filepath.Dir(outputFile), 0o755); err != nil {
		fail("create output directory: %v", err)
	}
	if err := os.WriteFile(outputFile, encoded, 0o644); err != nil {
		fail("write %s: %v", outputFile, err)
	}
}

func mergeRawMap(kind string, dst map[string]json.RawMessage, src map[string]json.RawMessage, file string) {
	for key, value := range src {
		if existing, ok := dst[key]; ok && string(existing) != string(value) {
			fail("conflicting %s %s in %s", kind, key, file)
		}
		dst[key] = value
	}
}

func collectSwaggerFiles(generatedDir string) ([]string, error) {
	files := []string{}
	err := filepath.WalkDir(generatedDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".swagger.json") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files, err
}

func fail(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
