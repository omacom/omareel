import QtQuick
import QtQuick.Controls
import QtQuick.Controls.impl
import QtQuick.Layouts
import Reel
import Reel.Ui

// The empty editor: the same window shell as the editing workspace, with no
// recording open and the two ways to pick one up.
ApplicationWindow {
    id: window
    visible: true
    width: 1440
    height: 900
    minimumWidth: 1100
    minimumHeight: 720
    title: "Reel"
    color: theme.surface
    font.family: theme.fontFamily
    font.pixelSize: theme.type.body
    readonly property string iconRoot: "qrc:/reel/assets/icons/lucide/"

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Rectangle {
            Layout.fillWidth: true
            Layout.preferredHeight: 48
            color: theme.surface

            Rectangle {
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                height: 1
                color: theme.hairline
            }

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: 16
                anchors.rightMargin: 16
                spacing: 8

                IconImage {
                    Layout.preferredWidth: 18
                    Layout.preferredHeight: 18
                    source: "qrc:/reel/assets/icons/reel.svg"
                    sourceSize: Qt.size(18, 18)
                    color: theme.textStrong
                }
                Label {
                    text: "reel"
                    font.family: theme.monoFamily
                    font.weight: Font.Bold
                    font.pixelSize: theme.type.body
                    color: theme.textStrong
                }
                Label {
                    text: "/"
                    font.family: theme.monoFamily
                    font.pixelSize: theme.type.body
                    color: theme.textFaint
                }
                Label {
                    text: "No recording open"
                    color: theme.textMuted
                    font.pixelSize: theme.type.body
                }
                Item { Layout.fillWidth: true }
            }
        }

        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            Rectangle {
                anchors.fill: parent
                color: theme.canvas
            }

            ColumnLayout {
                anchors.centerIn: parent
                width: Math.min(parent.width - 64, 440)
                spacing: 12

                Rectangle {
                    Layout.alignment: Qt.AlignHCenter
                    width: 56
                    height: 56
                    radius: theme.rounded ? 28 : 0
                    color: theme.fill
                    border.width: 1
                    border.color: theme.stroke
                    IconImage {
                        anchors.centerIn: parent
                        width: 26
                        height: 26
                        source: "qrc:/reel/assets/icons/reel.svg"
                        sourceSize: Qt.size(26, 26)
                        color: theme.textMuted
                    }
                }
                Label {
                    Layout.alignment: Qt.AlignHCenter
                    text: "No recording open"
                    color: theme.textStrong
                    font.pixelSize: theme.type.title
                    font.weight: Font.DemiBold
                }
                Label {
                    Layout.fillWidth: true
                    text: "Record with the Reel panel or `reel start`, then open a .reel bundle here."
                    color: theme.textMuted
                    font.pixelSize: theme.type.body
                    horizontalAlignment: Text.AlignHCenter
                    wrapMode: Text.WordWrap
                }
                RowLayout {
                    Layout.alignment: Qt.AlignHCenter
                    Layout.topMargin: 6
                    spacing: theme.space.md

                    OmButton {
                        text: "Open recording…"
                        icon.source: window.iconRoot + "folder-open.svg"
                        primary: true
                        onClicked: folderDialog.open()
                    }
                    OmButton {
                        text: "Show recordings"
                        icon.source: window.iconRoot + "film.svg"
                        bordered: true
                        onClicked: launcher.showRecordingsFolder()
                    }
                }
            }
        }
    }

    PortalFilePicker {
        id: folderDialog
        objectName: "welcomeBundlePicker"
        mode: PortalFilePicker.OpenFolder
        title: "Open a Reel recording"
        onAccepted: launcher.openBundle(selectedPath)
    }
}
