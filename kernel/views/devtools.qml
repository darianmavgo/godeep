import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "devtools_root"
    spacing: 6
    Label { objectName: "dt_title"; text: "DevTools"; font.pixelSize: 15; font.bold: true }
    ColumnLayout {
        objectName: "console"
        Layout.fillWidth: true
{{range .Console}}        Label { text: {{.Text}}; font.family: "monospace"; wrapMode: Text.Wrap; Layout.fillWidth: true }
{{else}}        Label { text: ""; visible: false }
{{end}}    }
    ColumnLayout {
        objectName: "network"
        Layout.fillWidth: true
{{range .Network}}        RowLayout {
            Label { text: {{.Method}}; font.bold: true }
            Label { text: {{.URL}}; Layout.fillWidth: true }
            Label { text: {{.Status}}; opacity: 0.7 }
        }
{{else}}        Label { text: ""; visible: false }
{{end}}    }
}