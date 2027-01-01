import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

RowLayout {
    objectName: "root"
    spacing: 6
    Button { objectName: "bar_launcher"; text: "GoDeep"; onClicked: godeep.input(objectName, "click", "") }
    Button { objectName: "bar_tile"; text: "Tile"; onClicked: godeep.input(objectName, "click", "") }
    RowLayout {
        objectName: "bar_windows"
{{range .Windows}}        Button { objectName: {{print "win_" .Idx}}; text: {{.Label}}; onClicked: godeep.input(objectName, "click", "") }
{{end}}    }
    Label { objectName: "bar_clock"; text: {{.ClockText}} }
    Button { objectName: "bar_restore"; text: "Restore"; onClicked: godeep.input(objectName, "click", "") }
}
