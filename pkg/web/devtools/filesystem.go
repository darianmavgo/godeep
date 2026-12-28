package devtools

import (
	"mime"
	"path"
	"strings"

	"godeep/pkg/web/content"
)

// FileSystem is the private files of a site
// (blink/renderer/modules/file_system_access/bucket_file_system_agent.cc).

func init() { Register("FileSystem", newFileSystem) }

func newFileSystem(s *Session) Part {
	return Part{Commands: s.inBuckets(Commands{"getDirectory": func(c *Call) (any, error) { return s.siteFolder(c) }})}
}

type siteFileShown struct {
	Name         string  `json:"name"`
	LastModified float64 `json:"lastModified"`
	Size         int64   `json:"size"`
	Type         string  `json:"type"`
}

func (s *Session) siteFolder(c *Call) (any, error) {
	var in struct {
		At struct {
			StorageKey string   `json:"storageKey"`
			Bucket     string   `json:"bucketName"`
			Path       []string `json:"pathComponents"`
		} `json:"bucketFileSystemLocator"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	var p *content.Page
	if s.page != nil {
		for _, o := range s.page.Tree() {
			if p == nil && o.StorageKey() != "" && o.StorageKey() == in.At.StorageKey {
				p = o
			}
		}
	}
	none := &Error{Code: invalidRequest, Message: "Storage Bucket not found."}
	if p == nil {
		return nil, none
	}
	if in.At.Bucket != "" && in.At.Bucket != "_default" && s.enterBucket(p, in.At.Bucket) != nil {
		return nil, none
	}
	l, err := p.SiteFolder(in.At.Path)
	if err != nil {
		_, why, _ := strings.Cut(err.Error(), ":")
		return nil, &Error{Code: serverError, Message: why}
	}
	name, dirs, files := "", []string{}, []siteFileShown{}
	if n := len(in.At.Path); n > 0 {
		name = in.At.Path[n-1]
	}
	for _, f := range l {
		if f.Dir {
			dirs = append(dirs, f.Name)
			continue
		}
		kind, _, _ := strings.Cut(mime.TypeByExtension(path.Ext(f.Name)), ";")
		files = append(files, siteFileShown{f.Name, float64(f.Modified) / 1000, f.Size, kind})
	}
	return map[string]any{"directory": map[string]any{"name": name, "nestedDirectories": dirs, "nestedFiles": files}}, nil
}
