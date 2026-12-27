package devtools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"encoding/json"
)

func TestPutFiles(t *testing.T) {
	at := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(at, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, site(t, map[string]string{"/": `<body><input type=file id=f onchange="f.files[0].text().then(t => out.id = [f.files[0].name, f.files[0].type, t].join())"><p id=out>`})+"/")
	o.do("DOM.getDocument", `{"depth":-1}`)
	files, _ := json.Marshal([]string{at})
	id := o.do("DOM.querySelector", `{"nodeId":1,"selector":"#f"}`)
	var got struct {
		Result struct {
			NodeID int `json:"nodeId"`
		}
	}
	_ = json.Unmarshal([]byte(id[len(id)-1]), &got)
	b, _ := json.Marshal(got.Result.NodeID)
	o.do("DOM.setFileInputFiles", `{"nodeId":`+string(b)+`,"files":`+string(files)+`}`)
	o.run("0")
	if l := o.do("DOM.getOuterHTML", `{"nodeId":1}`); !strings.Contains(l[len(l)-1], "note.txt,text/plain,hello") {
		t.Error(l)
	}
}
