import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    Label { text: "GoDeep Windows 11 Shell"; font.pixelSize: 20; font.bold: true }
    Label { objectName: "ws_note"; text: {{.Note}} }
    RowLayout {
        Button { objectName: "ws_try_15"; text: "Try Bar 15m"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "ws_try_stop"; text: "Restore Taskbar"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "ws_tile_dwindle"; text: "Tile"; onClicked: godeep.input(objectName, "click", "") }
    }
}
