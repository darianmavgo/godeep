import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    Label { objectName: "where"; text: {{.Path}}; font.pixelSize: 18; font.bold: true }
    RowLayout {
        Button { objectName: "volumes"; text: "Volumes"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "up"; text: "Up"; enabled: {{.CanUp}}; onClicked: godeep.input(objectName, "click", "") }
        TextField {
            objectName: "path"
            placeholderText: "host: or ram:notes"
            Layout.fillWidth: true
            onAccepted: godeep.input(objectName, "submit", text)
        }
    }
    Label { objectName: "note"; text: {{.Note}}; opacity: 0.7; wrapMode: Text.Wrap; Layout.fillWidth: true }
    ColumnLayout {
        objectName: "entries"
        Layout.fillWidth: true
{{range .Entries}}        RowLayout {
            Button { objectName: {{print "e_" .ID}}; text: {{.Name}}; onClicked: godeep.input(objectName, "click", "") }
            Label { text: {{.Meta}}; opacity: 0.65 }
        }
{{else}}        Label { text: ""; visible: false }
{{end}}    }
    Label {
        objectName: "body"
        text: {{.Body}}
        visible: {{.ShowBody}}
        wrapMode: Text.Wrap
        font.family: "monospace"
        Layout.fillWidth: true
    }
}
