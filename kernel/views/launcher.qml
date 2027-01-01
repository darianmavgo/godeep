import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    RowLayout {
        TextField { objectName: "launcher_query"; text: {{.Query}}; placeholderText: "Search apps, files, math, kill..."; Layout.fillWidth: true; onAccepted: godeep.input(objectName, "submit", text) }
        Button { objectName: "launcher_go"; text: "Run"; onClicked: godeep.input(objectName, "click", "") }
    }
    ColumnLayout {
        objectName: "launcher_hits"
{{range .Hits}}        Button { objectName: {{print "hit_" .Idx}}; text: {{.Title}}; onClicked: godeep.input(objectName, "click", "") }
{{end}}    }
    Label { objectName: "launcher_note"; text: {{.Note}} }
}
