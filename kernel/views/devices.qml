import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    Label { text: "Devices"; font.pixelSize: 18; font.bold: true }
    Label { objectName: "note"; text: {{.Note}}; opacity: 0.7 }
    ColumnLayout {
        objectName: "devices"
        Layout.fillWidth: true
{{range .Devices}}        RowLayout {
            Label { objectName: {{print "d_" .ID}}; text: {{.Name}}; font.bold: true }
            Label { text: {{.Meta}}; opacity: 0.7; Layout.fillWidth: true; elide: Text.ElideRight }
        }
{{else}}        Label { text: "No devices."; opacity: 0.7 }
{{end}}    }
    Label { text: "Ports"; font.pixelSize: 16; font.bold: true }
    ColumnLayout {
        objectName: "ports"
        Layout.fillWidth: true
{{range .Ports}}        RowLayout {
            Label { objectName: {{print "p_" .ID}}; text: {{.Name}}; font.bold: true }
            Label { text: {{.Meta}}; opacity: 0.7 }
        }
{{else}}        Label { text: "No ports."; opacity: 0.7 }
{{end}}    }
    Label { text: "Features"; font.pixelSize: 16; font.bold: true }
    ColumnLayout {
        objectName: "features"
        Layout.fillWidth: true
{{range .Features}}        RowLayout {
            Label { objectName: {{print "f_" .ID}}; text: {{.Name}}; font.bold: true }
            Label { text: {{.Meta}}; opacity: 0.7; Layout.fillWidth: true; wrapMode: Text.Wrap }
        }
{{else}}        Label { text: "No features."; opacity: 0.7 }
{{end}}    }
}
