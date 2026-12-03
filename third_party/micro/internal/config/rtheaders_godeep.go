package config

// godeep: micro's release builds generate runtime/syntax/*.hdr with
// `go generate`; godeep vendors the YAML only and makes each header from
// its syntax file the first time it is read (the same four lines
// runtime/syntax/make_headers.go writes).

import (
	"sync"

	yaml "gopkg.in/yaml.v2"
)

type yamlHeaderFile struct {
	src  RuntimeFile
	once *sync.Once
	data *[]byte
	err  *error
}

func (h yamlHeaderFile) Name() string { return h.src.Name() }

func (h yamlHeaderFile) Data() ([]byte, error) {
	h.once.Do(func() {
		src, err := h.src.Data()
		if err != nil {
			*h.err = err
			return
		}
		var y struct {
			FileType string `yaml:"filetype"`
			Detect   struct {
				FName     string `yaml:"filename"`
				Header    string `yaml:"header"`
				Signature string `yaml:"signature"`
			} `yaml:"detect"`
		}
		if err := yaml.Unmarshal(src, &y); err != nil {
			*h.err = err
			return
		}
		*h.data = []byte(y.FileType + "\n" + y.Detect.FName + "\n" + y.Detect.Header + "\n" + y.Detect.Signature + "\n")
	})
	return *h.data, *h.err
}

// addYamlHeaders adds a header for every built-in syntax file that has
// no .hdr of its own.
func addYamlHeaders() {
	have := map[string]bool{}
	for _, f := range allFiles[RTSyntaxHeader] {
		have[f.Name()] = true
	}
	for _, f := range allFiles[RTSyntax] {
		if _, ok := f.(assetFile); !ok || have[f.Name()] {
			continue
		}
		h := yamlHeaderFile{src: f, once: new(sync.Once), data: new([]byte), err: new(error)}
		allFiles[RTSyntaxHeader] = append(allFiles[RTSyntaxHeader], h)
	}
}
