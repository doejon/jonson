package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// defaultOpenapi is the OpenAPI version scaffold writes for a new service unless -openapi is given
const defaultOpenapi = "3.1.1"

// scaffold creates the contract files of a service and optionally a system; it never overwrites files
// An empty version takes the one of an existing errors.yaml, so one service keeps one version, else defaultOpenapi.
func scaffold(systemsDir, sys, version string, withHttp bool, stdout io.Writer) error {
	if version == "" {
		version = defaultOpenapi
		if v, err := readYaml(filepath.Join(systemsDir, "errors.yaml")); err == nil {
			if root, ok := v.(*obj); ok {
				if s, ok := root.m["openapi"].(string); ok {
					version = s
				}
			}
		}
	}
	if !reOpenapi.MatchString(version) {
		return fmt.Errorf("openapi version %q must be 3.0.x, 3.1.x or 3.2.x", version)
	}
	if sys != "" {
		if _, _, ok := systemNames(sys); !ok {
			return fmt.Errorf("system name %q must match [a-z][a-z0-9]*(-[a-z0-9]+)* and map to a Go package name", sys)
		}
	}
	files := []struct{ path, content string }{
		{filepath.Join(systemsDir, "errors.yaml"), errorsYaml(version)},
	}
	if sys != "" {
		files = append(files, struct{ path, content string }{filepath.Join(systemsDir, sys, sys+".yaml"), systemYaml(sys, version)})
	}
	if withHttp {
		files = append(files, struct{ path, content string }{filepath.Join(systemsDir, sys, sys+".http.yaml"), httpYaml(sys, version)})
	}
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			fmt.Fprintf(stdout, "%s: exists, skipped\n", f.path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(f.path, []byte(f.content), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s: created\n", f.path)
	}
	return nil
}

func errorsYaml(version string) string {
	var b strings.Builder
	b.WriteString("openapi: " + version + "\n")
	b.WriteString(`info:
  title: errors
  version: 1.0.0
components:
  schemas:
    ApiError:
      type: object
      required: [code, message]
      properties:
        code: { type: integer, format: int32 }
        message: { type: string }
        data: { $ref: '#/components/schemas/ApiErrorData' }
      x-api-errors:
`)
	for _, p := range predefinedErrors {
		fmt.Fprintf(&b, "        - { code: %d, name: %s, message: %s, httpStatus: %d }\n",
			p.err.Code, p.name, strconv.Quote(p.err.Message), httpStatusOf(p.err))
	}
	b.WriteString(`    ApiErrorData:
      type: object
      properties:
        path:
          type: array
          items: { type: string }
        details:
          type: array
          items: { $ref: '#/components/schemas/ApiError' }
        debug: { type: string }
`)
	return b.String()
}

func systemYaml(sys, version string) string {
	return strings.ReplaceAll(`openapi: `+version+`
info:
  title: <system>
  version: 1.0.0
paths:
  /<system>/get-by-uuid.v1:
    post:
      description: Returns a <system> entity by its uuid.
      operationId: getByUuidV1
      x-role: private
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: '#/components/schemas/GetByUuidV1Params' }
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema: { $ref: '#/components/schemas/GetByUuidV1Result' }
        4XX:
          description: Client error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
        5XX:
          description: Server error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
components:
  schemas:
    GetByUuidV1Params:
      type: object
      required: [uuid]
      properties:
        uuid: { type: string, format: uuid }
    GetByUuidV1Result:
      type: object
      required: [uuid]
      properties:
        uuid: { type: string, format: uuid }
`, "<system>", sys)
}

func httpYaml(sys, version string) string {
	return strings.ReplaceAll(`openapi: `+version+`
info:
  title: <system> http
  version: 1.0.0
paths:
  /<system>/files/{fileUuid}:
    get:
      description: Downloads a file by its uuid.
      operationId: downloadFileV1
      x-role: private
      parameters:
        - { name: fileUuid, in: path, required: true, schema: { type: string, format: uuid } }
      responses:
        '200':
          description: The file
          content:
            application/octet-stream: {}
        4XX:
          description: Client error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
        5XX:
          description: Server error
          content:
            application/json:
              schema: { $ref: '../errors.yaml#/components/schemas/ApiError' }
`, "<system>", sys)
}
