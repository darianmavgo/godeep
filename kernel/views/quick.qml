import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    Label { objectName: "q_vol_label"; text: {{print "Volume: " .AudioVolume "%"}}; font.bold: true }
    RowLayout {
        Button { objectName: "q_vol_down"; text: "-10%"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "q_mute"; text: "Mute"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "q_vol_up"; text: "+10%"; onClicked: godeep.input(objectName, "click", "") }
    }
    RowLayout {
        Button { objectName: "q_nightlight"; text: "Night Light"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "q_eco"; text: "EcoQoS"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "q_tile"; text: "Tile"; onClicked: godeep.input(objectName, "click", "") }
    }
    Label { objectName: "q_perf"; text: {{.PerfSummary}} }
    Label { objectName: "q_note"; text: {{.Note}} }
}
