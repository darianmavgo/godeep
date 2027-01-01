import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    RowLayout {
        TextField { objectName: "clip_query"; text: {{.Query}}; placeholderText: "Filter clipboard..."; Layout.fillWidth: true; onAccepted: godeep.input(objectName, "submit", text) }
        Button { objectName: "clip_capture"; text: "Capture"; onClicked: godeep.input(objectName, "click", "") }
    }
    ColumnLayout {
        objectName: "clip_items"
{{range .Items}}        Button { objectName: {{print "clip_copy_" .ID}}; text: {{.Preview}}; onClicked: godeep.input(objectName, "click", "") }
{{end}}    }
    Label { objectName: "clip_note"; text: {{.Note}} }
}
