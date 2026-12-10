import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import GoDeep 1.0

// Devices, ports and features. godeep sends the page (ui.view "devices").
ScrollView {
    id: page
    clip: true
    contentWidth: availableWidth

    GoDeepView {
        id: devicesView
        view: "devices"
        width: page.availableWidth - 32
        x: 16
        y: 16
        height: implicitHeight
    }

    Label {
        visible: devicesView.error !== ""
        text: devicesView.error
        color: "#e5484d"
        wrapMode: Text.Wrap
        width: page.availableWidth - 32
        x: 16
        y: devicesView.y + devicesView.height + 8
    }
}
