import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import Omareel.Ui

// Captions from the transcript, and cutting pauses and filler words. Transcription runs in the
// background with Omarchy's dictation engine; everything stays on this computer.
ColumnLayout {
    id: root
    spacing: theme.space.panelGap
    readonly property var settings: editor.project.captions || ({enabled: false, position: "bottom", size: 1, style: "phrase"})
    readonly property string captionStyle: settings.style || "phrase"
    readonly property var styles: [
        {label: "Phrase", value: "phrase"},
        {label: "Highlight", value: "highlight"},
        {label: "Short", value: "short"}
    ]
    readonly property string phase: editor.transcriptionState
    readonly property var positions: [{label: "Bottom", value: "bottom"}, {label: "Top", value: "top"}]
    property string savedPath: ""

    OmEmptyState {
        visible: !editor.hasAudio
        iconSource: "qrc:/omareel/assets/icons/lucide/volume-x.svg"
        title: "No audio in this recording"
        hint: "Captions and pause trimming need a recording with sound."
    }

    // What the transcript is, or why there is none.
    RowLayout {
        visible: editor.hasAudio
        Layout.fillWidth: true
        spacing: 8
        BusyIndicator {
            visible: root.phase === "analyzing" || root.phase === "transcribing"
            running: visible
            Layout.preferredWidth: 18
            Layout.preferredHeight: 18
        }
        Text {
            objectName: "transcriptionStatus"
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            color: root.phase === "failed" ? theme.record : theme.textMuted
            font.family: theme.fontFamily
            font.pixelSize: theme.type.small
            text: root.phase === "analyzing" ? "Listening for speech…"
                : root.phase === "transcribing" ? "Transcribing… " + Math.round(editor.transcriptionProgress * 100) + "%"
                : root.phase === "unavailable" || root.phase === "failed" ? editor.transcriptionMessage
                : editor.hasTranscript ? (editor.transcriptionMessage || editor.transcriptSummary)
                : "No transcript yet"
        }
        EditorButton {
            visible: root.phase !== "analyzing" && root.phase !== "transcribing"
            enabled: !editor.speechRunning
            text: editor.hasTranscript ? "Redo" : "Transcribe"
            onClicked: editor.transcribe()
        }
    }

    OmSeparator { visible: editor.hasAudio; Layout.fillWidth: true }

    EditorSwitch {
        visible: editor.hasAudio
        objectName: "captionsSwitch"
        text: "Show captions"
        description: editor.hasTranscript ? "Words from the transcript, in the preview and the export"
                                          : "Shown once the recording is transcribed"
        checked: root.settings.enabled
        onToggled: editor.setProjectValue("captions.enabled", checked)
    }
    ColumnLayout {
        visible: editor.hasAudio
        Layout.fillWidth: true
        spacing: theme.space.panelGap
        enabled: root.settings.enabled
        opacity: enabled ? 1 : .42
        Behavior on opacity { NumberAnimation { duration: 160 } }
        OmSettingRow {
            label: "Style"
            EditorComboBox {
                objectName: "captionStyleBox"
                Layout.preferredWidth: 150
                model: root.styles
                textRole: "label"
                currentIndex: Math.max(0, root.styles.findIndex(style => style.value === root.captionStyle))
                onActivated: editor.setProjectValue("captions.style", model[currentIndex].value)
            }
        }
        Text {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            color: theme.textMuted
            font.family: theme.fontFamily
            font.pixelSize: theme.type.small
            text: root.captionStyle === "highlight" ? "The word being spoken lights up in the theme's accent."
                : root.captionStyle === "short" ? "A few large words at a time, the spoken one lit. Made for vertical videos."
                : "Up to two lines at a time."
        }
        Text {
            objectName: "captionTimingNote"
            visible: editor.hasTranscript && root.captionStyle !== "phrase" && !editor.canRemoveFillers
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            color: theme.textMuted
            font.family: theme.fontFamily
            font.pixelSize: theme.type.small
            text: "Showing phrases: lighting words needs measured word timing. Install whisper-cpp, then Redo."
        }
        OmSettingRow {
            label: "Position"
            EditorComboBox {
                Layout.preferredWidth: 150
                model: root.positions
                textRole: "label"
                currentIndex: root.settings.position === "top" ? 1 : 0
                onActivated: editor.setProjectValue("captions.position", model[currentIndex].value)
            }
        }
        PanelSlider { Layout.fillWidth: true; label: "Size"; path: "captions.size"; from: .5; to: 2; value: root.settings.size; stepSize: .05; decimals: 2; suffix: "×" }
    }
    RowLayout {
        visible: editor.hasAudio && editor.hasTranscript
        Layout.fillWidth: true
        spacing: 8
        EditorButton {
            text: "Save .srt"
            onClicked: root.savedPath = editor.saveSubtitles("srt") || "-"
        }
        EditorButton {
            text: "Save .vtt"
            onClicked: root.savedPath = editor.saveSubtitles("vtt") || "-"
        }
        EditorButton {
            objectName: "saveAssButton"
            text: "Save .ass"
            onClicked: root.savedPath = editor.saveSubtitles("ass") || "-"
        }
        Item { Layout.fillWidth: true }
    }
    Text {
        visible: root.savedPath !== ""
        Layout.fillWidth: true
        elide: Text.ElideMiddle
        textFormat: Text.PlainText
        // "-": saving failed (the folder can't be written, or the disk is full).
        color: root.savedPath === "-" ? theme.record : theme.textMuted
        font.family: theme.fontFamily
        font.pixelSize: theme.type.small
        text: root.savedPath === "-" ? "Couldn't save the subtitles next to the export" : "Saved " + root.savedPath
    }

    OmSeparator { visible: editor.hasAudio; Layout.fillWidth: true }

    PanelHeading { visible: editor.hasAudio; text: "Tighten" }
    ColumnLayout {
        visible: editor.hasAudio
        Layout.fillWidth: true
        spacing: 6
        EditorButton {
            objectName: "trimPausesButton"
            Layout.fillWidth: true
            enabled: editor.pauseCount > 0
            text: !editor.pausesReady ? "Looking for pauses…"
                : editor.pauseCount > 0 ? "Trim " + editor.pauseCount + (editor.pauseCount === 1 ? " pause" : " pauses")
                : "No pauses to trim"
            onClicked: editor.trimPauses()
        }
        Text {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            color: theme.textMuted
            font.family: theme.fontFamily
            font.pixelSize: theme.type.small
            text: "Silences over a second shrink to 0.4 s, unless something changes on screen or you click, scroll, move the pointer or press a shortcut."
        }
        EditorButton {
            objectName: "removeFillersButton"
            Layout.fillWidth: true
            enabled: editor.fillerCount > 0
            text: editor.fillerCount > 0 ? "Remove " + editor.fillerCount + (editor.fillerCount === 1 ? " filler word" : " filler words")
                : !editor.hasTranscript ? "Filler words need a transcript"
                : editor.canRemoveFillers ? "No filler words" : "Remove filler words"
            onClicked: editor.removeFillerWords()
        }
        Text {
            objectName: "fillerTimingNote"
            visible: editor.hasTranscript && !editor.canRemoveFillers
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            color: theme.textMuted
            font.family: theme.fontFamily
            font.pixelSize: theme.type.small
            text: "Needs measured word timing: install whisper-cpp, then Redo."
        }
    }
}
