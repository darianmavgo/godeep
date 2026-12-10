import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    Label { objectName: "title"; text: {{.Title}}; font.pixelSize: 20; font.bold: true }
    Label { objectName: "remaining"; text: {{.Remaining}}; opacity: 0.7 }
    RowLayout {
        TextField { objectName: "site"; placeholderText: "cnn.com, x.com"; Layout.preferredWidth: 260; onAccepted: godeep.input(objectName, "submit", text) }
        Button { objectName: "block"; text: "Block"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "allow"; text: "Allow"; onClicked: godeep.input(objectName, "click", "") }
    }
    Flow {
        objectName: "presets"
        Layout.fillWidth: true
        spacing: 6
{{range .Presets}}        Button { objectName: {{print "preset_" .ID}}; text: {{.Name}}; flat: true; onClicked: godeep.input(objectName, "click", "") }
{{end}}    }
    RowLayout {
        Button { objectName: "start_25m"; text: "25 min"; enabled: {{not .Active}}; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "start_1h"; text: "1 hour"; enabled: {{not .Active}}; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "start_2h"; text: "2 hours"; enabled: {{not .Active}}; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "stop"; text: "Stop"; enabled: {{.Active}}; onClicked: godeep.input(objectName, "click", "") }
    }
    Button { objectName: "apply"; text: {{.ApplyLabel}}; enabled: {{not .InSync}}; onClicked: godeep.input(objectName, "click", "") }
    Label { objectName: "note"; text: {{.Note}}; wrapMode: Text.Wrap; Layout.fillWidth: true }
    Label { text: "Blocked sites"; font.bold: true }
    ColumnLayout {
        objectName: "blocked"
{{range .Blocked}}        RowLayout {
            Label { text: {{.Name}}; Layout.fillWidth: true }
            Button { objectName: {{print "unblock_" .ID}}; text: "Remove"; onClicked: godeep.input(objectName, "click", "") }
        }
{{else}}        Label { text: "Nothing blocked yet."; opacity: 0.7 }
{{end}}    }
    Label { text: "Always allowed"; font.bold: true }
    ColumnLayout {
        objectName: "allowed"
{{range .Allowed}}        RowLayout {
            Label { text: {{.Name}}; Layout.fillWidth: true }
            Button { objectName: {{print "unallow_" .ID}}; text: "Remove"; onClicked: godeep.input(objectName, "click", "") }
        }
{{else}}        Label { text: "None."; opacity: 0.7 }
{{end}}    }
}
