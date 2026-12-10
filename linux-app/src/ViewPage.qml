import QtQuick
import QtQuick.Controls
import GoDeep 1.0

// A page that is one of godeep's views, filling the page: godeep sends
// all of it (ui.view; its qml/template in kernel/views/VIEW.qml, most in
// the Banquet bar frame, pkg/banquetframe) and decides what every input
// means. Nothing about the view lives here.
Item {
    id: page
    property alias view: host.view

    GoDeepView {
        id: host
        anchors.fill: parent
        fill: true
    }

    Label {
        visible: host.error !== ""
        text: host.error
        color: "#e5484d"
        wrapMode: Text.Wrap
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: 16
    }
}
