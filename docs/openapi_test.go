package docs

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedOpenAPIIncludesAnnotatedQueryPaths(t *testing.T) {
	t.Parallel()

	// Swagger 控制台读取的是内嵌 openapi.json，必须覆盖 proto 中声明的全部链上 REST Query 路径。
	openAPIBytes, err := Static.ReadFile("static/openapi.json")
	if err != nil {
		t.Fatalf("read embedded openapi: %v", err)
	}

	var spec struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPIBytes, &spec); err != nil {
		t.Fatalf("decode embedded openapi: %v", err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}

	queryProtoFiles, err := filepath.Glob(filepath.Join(wd, "..", "proto", "orchain", "*", "v1", "query.proto"))
	if err != nil {
		t.Fatalf("glob query proto files: %v", err)
	}
	if len(queryProtoFiles) == 0 {
		t.Fatal("query proto files not found")
	}

	httpGetPattern := regexp.MustCompile(`option\s*\(google\.api\.http\)\.get\s*=\s*"([^"]+)"`)
	for _, queryProtoFile := range queryProtoFiles {
		content, err := os.ReadFile(queryProtoFile)
		if err != nil {
			t.Fatalf("read %s: %v", queryProtoFile, err)
		}

		for _, match := range httpGetPattern.FindAllStringSubmatch(string(content), -1) {
			path := match[1]
			if _, ok := spec.Paths[path]; !ok {
				t.Errorf("embedded openapi is missing annotated query path %s from %s", path, filepath.ToSlash(queryProtoFile))
			}
		}
	}
}

// 控制台模板会嵌入节点，渲染结果应当在 HTML 文档结束处停止，避免混入复制页面时附带的文字。
func TestConsoleResponseEndsWithHTML(t *testing.T) {
	t.Parallel()
	res := httptest.NewRecorder()
	handler("OR Chain")(res, httptest.NewRequest("GET", "/", nil))
	if !strings.HasSuffix(strings.TrimSpace(res.Body.String()), "</html>") {
		t.Fatal("unexpected content after the API console document")
	}
}
