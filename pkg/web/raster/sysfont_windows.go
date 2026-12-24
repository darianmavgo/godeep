package skia

import (
	"cmp"
	"os"
	"path/filepath"
)

const windowsMetrics = true

// The fonts of Windows, and what Chrome takes for the names that aren't fonts.
func init() {
	dir := filepath.Join(cmp.Or(os.Getenv("WINDIR"), `C:\Windows`), "Fonts") + `\`
	addFallbacks(
		[2]string{dir + "seguisym.ttf", ""},
		[2]string{dir + "YuGothR.ttc", dir + "YuGothB.ttc"},
		[2]string{dir + "msgothic.ttc", ""},
		[2]string{dir + "msyh.ttc", dir + "msyhbd.ttc"},
		[2]string{dir + "malgun.ttf", dir + "malgunbd.ttf"},
		[2]string{dir + "LeelawUI.ttf", dir + "LeelaUIb.ttf"},
		[2]string{dir + "Nirmala.ttc", ""},
		[2]string{dir + "segoeui.ttf", dir + "segoeuib.ttf"},
		[2]string{dir + "mmrtext.ttf", dir + "mmrtextb.ttf"},
		[2]string{dir + "ebrima.ttf", dir + "ebrimabd.ttf"},
		[2]string{dir + "himalaya.ttf", ""},
	)
	emojiFont = &fallback{load: func(bool) ([]byte, error) { return os.ReadFile(dir + "seguiemj.ttf") }}
	for name, files := range map[string][]string{
		"arial":                  {"arial.ttf", "arialbd.ttf", "ariali.ttf", "arialbi.ttf"},
		"arial black":            {"ariblk.ttf"},
		"bahnschrift":            {"bahnschrift.ttf"},
		"calibri":                {"calibri.ttf", "calibrib.ttf", "calibrii.ttf", "calibriz.ttf"},
		"cambria":                {"cambria.ttc", "cambriab.ttf", "cambriai.ttf", "cambriaz.ttf"},
		"candara":                {"candara.ttf", "candarab.ttf", "candarai.ttf", "candaraz.ttf"},
		"century gothic":         {"gothic.ttf", "gothicb.ttf", "gothici.ttf", "gothicbi.ttf"},
		"comic sans ms":          {"comic.ttf", "comicbd.ttf", "comici.ttf", "comicz.ttf"},
		"consolas":               {"consola.ttf", "consolab.ttf", "consolai.ttf", "consolaz.ttf"},
		"constantia":             {"constan.ttf", "constanb.ttf", "constani.ttf", "constanz.ttf"},
		"corbel":                 {"corbel.ttf", "corbelb.ttf", "corbeli.ttf", "corbelz.ttf"},
		"courier new":            {"cour.ttf", "courbd.ttf", "couri.ttf", "courbi.ttf"},
		"franklin gothic medium": {"framd.ttf", "", "framdit.ttf"},
		"garamond":               {"gara.ttf", "garabd.ttf", "garait.ttf"},
		"georgia":                {"georgia.ttf", "georgiab.ttf", "georgiai.ttf", "georgiaz.ttf"},
		"impact":                 {"impact.ttf"},
		"lucida console":         {"lucon.ttf"},
		"lucida sans unicode":    {"l_10646.ttf"},
		"palatino linotype":      {"pala.ttf", "palab.ttf", "palai.ttf", "palabi.ttf"},
		"segoe ui":               {"segoeui.ttf", "segoeuib.ttf", "segoeuii.ttf", "segoeuiz.ttf"},
		"segoe ui symbol":        {"seguisym.ttf"},
		"sylfaen":                {"sylfaen.ttf"},
		"tahoma":                 {"tahoma.ttf", "tahomabd.ttf"},
		"times new roman":        {"times.ttf", "timesbd.ttf", "timesi.ttf", "timesbi.ttf"},
		"trebuchet ms":           {"trebuc.ttf", "trebucbd.ttf", "trebucit.ttf", "trebucbi.ttf"},
		"verdana":                {"verdana.ttf", "verdanab.ttf", "verdanai.ttf", "verdanaz.ttf"},
	} {
		families[name] = installed(dir, files...)
	}
	more := func(name string, weight int, files ...string) {
		for i, f := range files {
			families[name].fonts = append(families[name].fonts, &fontFile{weight: weight, italic: i == 1, path: dir + f})
		}
	}
	more("arial", 900, "ariblk.ttf")
	more("calibri", 300, "calibril.ttf", "calibrili.ttf")
	more("segoe ui", 300, "segoeuil.ttf", "seguili.ttf")
	more("segoe ui", 350, "segoeuisl.ttf", "seguisli.ttf")
	more("segoe ui", 600, "seguisb.ttf", "seguisbi.ttf")
	more("segoe ui", 900, "seguibl.ttf", "seguibli.ttf")
	genericFamilies = map[string]string{
		"serif": "times new roman", "sans-serif": "arial", "monospace": "consolas", "system-ui": "segoe ui",
		"cursive": "comic sans ms", "fantasy": "impact", "math": "cambria",
		"helvetica": "arial", "times": "times new roman", "courier": "courier new",
	}
}
