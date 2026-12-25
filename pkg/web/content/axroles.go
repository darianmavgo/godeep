package content

import "strings"

// The roles of the accessibility tree have Chromium's own names (ui/accessibility/
// ax_enums.mojom). axNumber is what the protocol calls chromeRole.
var axNumber = map[string]int{
	"Unknown": 181, "Abbr": 1, "Alert": 2, "AlertDialog": 3, "Application": 4, "Article": 5,
	"Audio": 6, "Banner": 7, "Blockquote": 8, "Button": 9, "Canvas": 10, "Caption": 11,
	"Caret": 12, "Cell": 13, "CheckBox": 14, "Client": 15, "Code": 16, "ColorWell": 17,
	"Column": 18, "ColumnHeader": 19, "ComboBoxGrouping": 20, "ComboBoxMenuButton": 21, "ComboBoxSelect": 209, "Complementary": 22,
	"Comment": 23, "ContentDeletion": 24, "ContentInsertion": 25, "ContentInfo": 26, "Date": 27, "DateTime": 28,
	"Definition": 29, "DescriptionList": 30, "Desktop": 33, "Details": 34, "Dialog": 35, "DisclosureTriangle": 37,
	"DisclosureTriangleGrouped": 210, "DocAbstract": 38, "DocAcknowledgments": 39, "DocAfterword": 40, "DocAppendix": 41, "DocBackLink": 42,
	"DocBiblioEntry": 43, "DocBibliography": 44, "DocBiblioRef": 45, "DocChapter": 46, "DocColophon": 47, "DocConclusion": 48,
	"DocCover": 49, "DocCredit": 50, "DocCredits": 51, "DocDedication": 52, "DocEndnote": 53, "DocEndnotes": 54,
	"DocEpigraph": 55, "DocEpilogue": 56, "DocErrata": 57, "DocExample": 58, "DocFootnote": 59, "DocForeword": 60,
	"DocGlossary": 61, "DocGlossRef": 62, "DocIndex": 63, "DocIntroduction": 64, "DocNoteRef": 65, "DocNotice": 66,
	"DocPageBreak": 67, "DocPageFooter": 68, "DocPageHeader": 69, "DocPageList": 70, "DocPart": 71, "DocPreface": 72,
	"DocPrologue": 73, "DocPullquote": 74, "DocQna": 75, "DocSubtitle": 76, "DocTip": 77, "DocToc": 78,
	"Document": 79, "EmbeddedObject": 80, "Emphasis": 81, "Feed": 82, "Figcaption": 83, "Figure": 84,
	"Footer": 85, "SectionFooter": 86, "Form": 87, "GenericContainer": 88, "GraphicsDocument": 89, "GraphicsObject": 90,
	"GraphicsSymbol": 91, "Grid": 92, "GridCell": 212, "Group": 93, "Header": 94, "SectionHeader": 95,
	"Heading": 96, "Iframe": 97, "IframePresentational": 98, "Image": 99, "ImeCandidate": 100, "InlineTextBox": 101,
	"InputTime": 102, "Keyboard": 103, "LabelText": 104, "LayoutTable": 105, "LayoutTableCell": 106, "LayoutTableRow": 107,
	"Legend": 108, "LineBreak": 109, "Link": 110, "List": 111, "ListBox": 112, "ListBoxOption": 113,
	"ListGrid": 114, "ListItem": 115, "ListMarker": 116, "Log": 117, "Main": 118, "Mark": 119,
	"Marquee": 120, "Math": 121, "MathMLFraction": 188, "MathMLIdentifier": 189, "MathMLMath": 187, "MathMLMultiscripts": 190,
	"MathMLNoneScript": 191, "MathMLNumber": 192, "MathMLOperator": 193, "MathMLOver": 194, "MathMLPrescriptDelimiter": 195, "MathMLRoot": 196,
	"MathMLRow": 197, "MathMLSquareRoot": 198, "MathMLStringLiteral": 199, "MathMLSub": 200, "MathMLSubSup": 201, "MathMLSup": 202,
	"MathMLTable": 203, "MathMLTableCell": 204, "MathMLTableRow": 205, "MathMLText": 206, "MathMLUnder": 207, "MathMLUnderOver": 208,
	"Menu": 122, "MenuBar": 123, "MenuItem": 124, "MenuItemCheckBox": 125, "MenuItemRadio": 126, "MenuItemSeparator": 213,
	"MenuListOption": 127, "MenuListPopup": 128, "Meter": 129, "Navigation": 130, "None": 0, "Note": 131,
	"Pane": 132, "Paragraph": 133, "PdfActionableHighlight": 134, "PdfRoot": 135, "PluginObject": 136, "PopUpButton": 137,
	"ProgressIndicator": 140, "RadioButton": 141, "RadioGroup": 142, "Region": 143, "RootWebArea": 144, "Row": 145,
	"RowGroup": 146, "RowHeader": 147, "Ruby": 148, "RubyAnnotation": 149, "ScrollBar": 150, "ScrollView": 151,
	"Search": 152, "SearchBox": 153, "Section": 154, "SectionWithoutName": 211, "Slider": 155, "SpinButton": 156,
	"Splitter": 157, "StaticText": 158, "Status": 159, "Strong": 160, "Subscript": 185, "Suggestion": 161,
	"Superscript": 186, "SvgRoot": 162, "Switch": 163, "Tab": 164, "TabList": 165, "TabPanel": 166,
	"Table": 167, "TableHeaderContainer": 168, "Term": 169, "TextField": 170, "TextFieldWithComboBox": 171, "Time": 172,
	"Timer": 173, "TitleBar": 174, "ToggleButton": 175, "Toolbar": 176, "Tooltip": 177, "Tree": 178,
	"TreeGrid": 179, "TreeItem": 180, "Video": 182, "WebView": 183, "Window": 184,
}

// axAria are the ARIA roles by those names, where one isn't the other in lower
// case. The first name is what an element with that role attribute gets.
var axAria = map[string][]string{}

func init() {
	for _, l := range strings.Fields(`alert=Alert alertdialog=AlertDialog application=Application article=Article banner=Banner,Header blockquote=Blockquote
button=Button,ToggleButton,PopUpButton caption=Caption cell=Cell checkbox=CheckBox code=Code columnheader=ColumnHeader
combobox=ComboBoxGrouping,ComboBoxMenuButton,ComboBoxSelect,TextFieldWithComboBox comment=Comment complementary=Complementary contentinfo=ContentInfo,Footer
definition=Definition deletion=ContentDeletion dialog=Dialog document=Document emphasis=Emphasis feed=Feed figure=Figure form=Form
generic=GenericContainer,SectionWithoutName grid=Grid gridcell=GridCell group=Group,Details heading=Heading image=Image insertion=ContentInsertion link=Link list=List
listbox=ListBox listitem=ListItem log=Log main=Main mark=Mark marquee=Marquee math=Math menu=Menu menubar=MenuBar menuitem=MenuItem
menuitemcheckbox=MenuItemCheckBox menuitemradio=MenuItemRadio meter=Meter navigation=Navigation none=None note=Note option=ListBoxOption,MenuListOption
paragraph=Paragraph progressbar=ProgressIndicator radio=RadioButton radiogroup=RadioGroup region=Region row=Row rowgroup=RowGroup rowheader=RowHeader
scrollbar=ScrollBar search=Search searchbox=SearchBox separator=Splitter slider=Slider spinbutton=SpinButton status=Status strong=Strong subscript=Subscript
suggestion=Suggestion superscript=Superscript switch=Switch tab=Tab table=Table tablist=TabList tabpanel=TabPanel term=Term time=Time textbox=TextField
timer=Timer toolbar=Toolbar tooltip=Tooltip tree=Tree treegrid=TreeGrid treeitem=TreeItem sectionfooter=SectionFooter sectionheader=SectionHeader
doc-backlink=DocBackLink doc-biblioentry=DocBiblioEntry doc-biblioref=DocBiblioRef doc-glossref=DocGlossRef doc-noteref=DocNoteRef doc-pagebreak=DocPageBreak
doc-pagefooter=DocPageFooter doc-pageheader=DocPageHeader doc-pagelist=DocPageList graphics-document=GraphicsDocument graphics-object=GraphicsObject
graphics-symbol=GraphicsSymbol`) {
		aria, names, _ := strings.Cut(l, "=")
		axAria[aria] = strings.Split(names, ",")
	}
	for name := range axNumber {
		if rest, ok := strings.CutPrefix(name, "Doc"); ok && name != "Document" && rest == rest[:1]+strings.ToLower(rest[1:]) {
			axAria["doc-"+strings.ToLower(rest)] = []string{name}
		}
	}
	for aria, names := range axAria {
		for _, n := range names {
			axAriaOf[n] = aria
		}
	}
	for old, now := range map[string]string{"directory": "list", "img": "image", "presentation": "none"} { // understood, but not given out
		axAria[old] = axAria[now]
	}
}

var axAriaOf = map[string]string{}

// AXRole is what the protocol says of a role: ARIA's name, if it has one, and
// otherwise Chromium's own, and its number.
func AXRole(role string) (name string, own bool, number int) {
	if a := axAriaOf[role]; a != "" {
		return a, false, axNumber[role]
	}
	return role, true, axNumber[role]
}

type axSet map[string]bool

func axNames(s string) axSet {
	m := axSet{}
	for _, n := range strings.Fields(s) {
		m[n] = true
	}
	return m
}

var (
	axClickable = axNames(`Button CheckBox ColorWell ComboBoxMenuButton ComboBoxSelect Date DateTime DisclosureTriangle DisclosureTriangleGrouped DocBackLink
DocBiblioRef DocGlossRef DocNoteRef InputTime Link ListBox ListBoxOption MenuItem MenuItemCheckBox MenuItemRadio MenuListOption PopUpButton RadioButton
SearchBox SpinButton Switch Tab TextField TextFieldWithComboBox ToggleButton`)
	axControl = axNames(`Button CheckBox ColorWell ComboBoxMenuButton ComboBoxSelect Date DateTime DisclosureTriangle DisclosureTriangleGrouped InputTime ListBox
MenuItem MenuItemCheckBox MenuItemRadio MenuListOption PopUpButton RadioButton ScrollBar SearchBox Slider SpinButton Switch Tab TextField
TextFieldWithComboBox ToggleButton Tree TreeGrid TreeItem`)
	// axShown are never left out of the tree for being dull.
	axShown = axNames(`Abbr Application Article Audio Banner Blockquote Code Complementary ContentDeletion ContentInfo ContentInsertion Definition DescriptionList
Details Dialog DocAcknowledgments DocAfterword DocAppendix DocBibliography DocChapter DocConclusion DocCredits DocEndnotes DocEpilogue DocErrata
DocForeword DocGlossary DocIntroduction DocPart DocPreface DocPrologue DocToc Emphasis Figcaption Figure Footer Form Header List ListItem Main Mark Math
MathMLMath MathMLFraction MathMLIdentifier MathMLMultiscripts MathMLNoneScript MathMLNumber MathMLOperator MathMLOver MathMLPrescriptDelimiter
MathMLRoot MathMLRow MathMLSquareRoot MathMLStringLiteral MathMLSub MathMLSubSup MathMLSup MathMLTable MathMLTableCell MathMLTableRow MathMLText
MathMLUnder MathMLUnderOver Meter MenuBar MenuItem MenuItemCheckBox MenuItemRadio MenuListOption MenuListPopup Navigation PluginObject
ProgressIndicator Region Ruby Search Section Splitter Subscript Superscript Strong Term Time Video`)
	axRange     = axNames(`Meter ProgressIndicator ScrollBar Slider SpinButton Splitter`)
	axTextField = axNames(`TextField SearchBox TextFieldWithComboBox SpinButton`)
	axSettable  = axNames(`ColorWell Date DateTime InputTime ScrollBar SearchBox Slider SpinButton Splitter TextField TextFieldWithComboBox`)
	axCheckable = axNames(`CheckBox ListBoxOption MenuItemCheckBox MenuItemRadio RadioButton Switch ToggleButton TreeItem`)
	axPicked    = axNames(`ListBoxOption MenuListOption Tab TreeItem`) // aria-selected is required of them, or goes without saying
	axTable     = axNames(`Table Grid TreeGrid LayoutTable`)
	axRow       = axNames(`Row LayoutTableRow`)
	axCell      = axNames(`Cell GridCell ColumnHeader RowHeader LayoutTableCell`)

	// axFromContents are named by what is in them.
	axFromContents = axNames(`Button ToggleButton PopUpButton Cell CheckBox ColumnHeader GridCell Heading Link MenuItem MenuItemCheckBox MenuItemRadio
ListBoxOption MenuListOption RadioButton RowHeader Switch Tab Tooltip TreeItem DocBackLink DocBiblioRef DocGlossRef DocNoteRef DocSubtitle
GraphicsObject Term Math DisclosureTriangle DisclosureTriangleGrouped LayoutTableCell LineBreak ListMarker StaticText`)
	// axInName give what is in them to the name of what they are in.
	axInName = axNames(`DescriptionList List Abbr Canvas Caption Code ContentDeletion ContentInsertion Definition Details Emphasis Figcaption Footer
GenericContainer InlineTextBox LabelText LayoutTable LayoutTableRow Legend ListItem Mark None Paragraph Region Ruby Section SectionWithoutName Strong
Subscript Superscript SvgRoot Time`)
	axNameless = axNames(`Caption Code Definition ContentDeletion Emphasis GenericContainer SectionWithoutName ContentInsertion Mark None Paragraph Strong
Subscript Suggestion Superscript Term Time`)

	// What the ARIA attributes may be said of, by ARIA role.
	axExpands  = axNames(`application button checkbox columnheader combobox gridcell link menuitem menuitemcheckbox menuitemradio row rowheader switch tab treeitem`)
	axRequires = axNames(`checkbox columnheader combobox gridcell listbox radiogroup rowheader searchbox spinbutton switch textbox tree treegrid`)
	axReadOnly = axNames(`checkbox columnheader combobox grid gridcell listbox radiogroup rowheader searchbox slider spinbutton switch textbox treegrid`)
	axTurned   = map[string]string{"listbox": "vertical", "menu": "vertical", "menubar": "horizontal", "radiogroup": "", "scrollbar": "vertical", "separator": "horizontal",
		"slider": "horizontal", "tablist": "horizontal", "toolbar": "horizontal", "tree": "vertical", "treegrid": ""}
	// axUndoes are the attributes that make role=none count for nothing.
	axUndoes = axNames(`aria-atomic aria-braillelabel aria-brailleroledescription aria-busy aria-controls aria-current aria-describedby aria-description
aria-details aria-flowto aria-keyshortcuts aria-label aria-labeledby aria-labelledby aria-live aria-owns aria-relevant aria-roledescription`)
)

// axTag are the roles of elements that need no more than their name.
var axTag = map[string]string{"img": "Image", "details": "Details", "textarea": "TextField", "h1": "Heading", "h2": "Heading", "h3": "Heading", "h4": "Heading",
	"h5": "Heading", "h6": "Heading", "menu": "List", "ul": "List", "ol": "List", "dir": "List", "meter": "Meter", "progress": "ProgressIndicator", "output": "Status",
	"p": "Paragraph", "label": "LabelText", "legend": "Legend", "ruby": "Ruby", "dl": "DescriptionList", "audio": "Audio", "video": "Video", "dd": "Definition",
	"dfn": "Term", "dt": "Term", "rp": "RubyAnnotation", "rt": "RubyAnnotation", "form": "Form", "abbr": "Abbr", "article": "Article", "code": "Code", "em": "Emphasis",
	"strong": "Strong", "search": "Search", "del": "ContentDeletion", "s": "ContentDeletion", "ins": "ContentInsertion", "sub": "Subscript", "sup": "Superscript",
	"main": "Main", "mark": "Mark", "nav": "Navigation", "aside": "Complementary", "section": "Section", "address": "Group", "hgroup": "Group", "dialog": "Dialog",
	"html": "GenericContainer", "iframe": "Iframe", "frame": "Iframe", "header": "Header", "footer": "Footer", "blockquote": "Blockquote", "caption": "Caption",
	"figcaption": "Figcaption", "figure": "Figure", "time": "Time", "embed": "EmbeddedObject", "object": "PluginObject", "hr": "Splitter", "fieldset": "Group",
	"optgroup": "Group", "canvas": "Canvas"}

var axInput = map[string]string{"button": "Button", "reset": "Button", "submit": "Button", "checkbox": "CheckBox", "date": "Date", "datetime-local": "DateTime",
	"month": "DateTime", "week": "DateTime", "file": "Button", "radio": "RadioButton", "number": "SpinButton", "range": "Slider", "search": "SearchBox",
	"color": "ColorWell", "time": "InputTime", "image": "Button"}

var axMath = map[string]string{"math": "MathMLMath", "mfrac": "MathMLFraction", "mi": "MathMLIdentifier", "mmultiscripts": "MathMLMultiscripts", "mn": "MathMLNumber",
	"mo": "MathMLOperator", "mover": "MathMLOver", "munder": "MathMLUnder", "munderover": "MathMLUnderOver", "mroot": "MathMLRoot", "mrow": "MathMLRow",
	"annotation-xml": "MathMLRow", "maction": "MathMLRow", "merror": "MathMLRow", "mpadded": "MathMLRow", "mphantom": "MathMLRow", "mstyle": "MathMLRow",
	"semantics": "MathMLRow", "mprescripts": "MathMLPrescriptDelimiter", "none": "MathMLNoneScript", "msqrt": "MathMLSquareRoot", "ms": "MathMLStringLiteral",
	"msub": "MathMLSub", "msubsup": "MathMLSubSup", "msup": "MathMLSup", "mtable": "MathMLTable", "mtd": "MathMLTableCell", "mtr": "MathMLTableRow",
	"mtext": "MathMLText", "annotation": "MathMLText"}
