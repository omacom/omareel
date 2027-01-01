import QtQuick
import QtQuick.Effects
import QtMultimedia
import Quickshell
import Quickshell.Io
import Quickshell.Wayland
import "Model.js" as Model

// The live webcam bubble shown while a take records, drawn with the editor's
// CameraOverlay geometry and default bubble style. The recorder publishes the
// stream URL, recorded rectangle, style and camera dimensions in
// webcam-preview.json; the layer namespace starts with `reel-`, so the Reel
// capture plugin keeps this display-only surface out of screen.mp4.
Item {
  id: root

  property var preview: null
  property bool active: false
  property bool videoFailed: false
  property real zoom: 1
  property string previewText: ""

  readonly property string home: Quickshell.env("HOME") || ""
  readonly property string runtimeDir: {
    var runtime = Quickshell.env("XDG_RUNTIME_DIR") || ""
    if (runtime) return runtime + "/reel"
    return (Quickshell.env("XDG_STATE_HOME") || root.home + "/.local/state") + "/omarchy/reel/run"
  }
  readonly property string previewPath: root.runtimeDir + "/webcam-preview.json"
  readonly property string zoomPath: root.runtimeDir + "/zoom-factor"

  readonly property var screens: Quickshell.screens || []
  readonly property string monitorName: root.preview ? String(root.preview.monitor || "") : ""
  readonly property string url: root.preview ? String(root.preview.url || "") : ""
  readonly property var geometry: Model.webcamGeometry(root.preview, root.zoom)

  function screenForMonitor(name) {
    var list = root.screens
    var first = list.length > 0 ? list[0] : null
    for (var i = 0; i < list.length; i++) {
      if (String(list[i].name) === name) return list[i]
    }
    return first
  }
  readonly property var targetScreen: root.active ? root.screenForMonitor(root.monitorName) : null

  function clearPreview() {
    if (!root.active && root.preview === null && !root.videoFailed && root.zoom === 1) return
    root.active = false
    root.preview = null
    root.videoFailed = false
    root.zoom = 1
    if (player) player.stop()
  }

  function clearMissingPreview() {
    root.previewText = ""
    root.clearPreview()
  }

  function applyMeta(text) {
    var raw = String(text || "")
    // The periodic reload keeps noticing a deleted record; an unchanged file
    // must not retrigger playback or undo a failed-stream hide.
    if (raw === root.previewText) return
    root.previewText = raw
    var parsed = Model.parseWebcamPreview(raw)
    if (!parsed) {
      root.clearPreview()
      return
    }
    root.preview = parsed
    root.videoFailed = false
    root.active = true
    root.reloadZoom()
    if (player) player.play()
  }

  function applyZoom(text) {
    var value = Number(String(text || "").trim())
    if (!isFinite(value) || value < 1) value = 1
    value = Math.min(4, value)
    if (root.zoom !== value) root.zoom = value
  }

  function reloadZoom() {
    if (zoomFile.loaded) zoomFile.reload()
  }

  FileView {
    id: previewFile
    path: root.previewPath
    watchChanges: true
    printErrors: false
    onFileChanged: reload()
    onLoaded: root.applyMeta(text())
    onLoadFailed: root.clearMissingPreview()
  }

  // FileView stops watching a deleted runtime file, so the timer also notices
  // the recorder removing the preview record at stop and a later take.
  Timer {
    interval: root.active ? 250 : 1000
    repeat: true
    running: true
    onTriggered: previewFile.reload()
  }

  FileView {
    id: zoomFile
    path: root.zoomPath
    watchChanges: true
    printErrors: false
    onFileChanged: reload()
    onLoaded: root.applyZoom(text())
    onLoadFailed: root.zoom = 1
  }

  Timer {
    interval: 100
    repeat: true
    running: root.active
    onTriggered: zoomFile.reload()
  }

  PanelWindow {
    id: overlay
    screen: root.targetScreen
    visible: root.active && root.targetScreen !== null
    anchors { top: true; bottom: true; left: true; right: true }
    color: "transparent"
    exclusionMode: ExclusionMode.Ignore
    WlrLayershell.layer: WlrLayer.Overlay
    WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
    WlrLayershell.namespace: "reel-webcam"
    // Visual only: never intercept the pointer or keyboard.
    mask: Region {}

    Item {
      id: stage
      x: root.preview ? root.preview.target.x : 0
      y: root.preview ? root.preview.target.y : 0
      width: root.preview ? root.preview.target.width : 1
      height: root.preview ? root.preview.target.height : 1
      clip: true

      Item {
        id: bubble
        x: root.geometry.bubbleX
        y: root.geometry.bubbleY
        width: root.geometry.bubbleWidth
        height: root.geometry.bubbleHeight
        visible: root.active && !root.videoFailed

        readonly property real borderWidth: root.geometry.borderWidth
        readonly property real outerRadius: root.geometry.outerRadius
        readonly property real shadowX: root.geometry.shadowX
        readonly property real shadowY: root.geometry.shadowY
        readonly property int rotation: root.geometry.rotation
        readonly property bool flipHorizontal: root.geometry.flipHorizontal
        readonly property bool quarterTurn: root.geometry.quarterTurn

        Rectangle {
          id: shadowShape
          x: -bubble.borderWidth
          y: -bubble.borderWidth
          width: parent.width + 2 * bubble.borderWidth
          height: parent.height + 2 * bubble.borderWidth
          radius: bubble.outerRadius
          color: Qt.rgba(0, 0, 0, 1)
          layer.enabled: true
          antialiasing: true
        }
        MultiEffect {
          anchors.fill: shadowShape
          source: shadowShape
          shadowEnabled: true
          shadowColor: Qt.rgba(0, 0, 0, 1)
          shadowOpacity: 0.28
          shadowBlur: Math.min(1, 23 / 64)
          shadowHorizontalOffset: bubble.shadowX
          shadowVerticalOffset: bubble.shadowY
          autoPaddingEnabled: true
        }
        Item {
          id: cameraClip
          z: 2
          anchors.fill: parent
          clip: true
          layer.enabled: bubble.outerRadius > 0
          layer.effect: MultiEffect {
            maskEnabled: true
            maskSource: cameraMask
          }
          Rectangle {
            id: cameraMask
            anchors.fill: parent
            radius: shadowShape.radius
            color: "white"
            visible: false
            layer.enabled: true
          }
          Rectangle {
            anchors.fill: parent
            color: Qt.rgba(0, 0, 0, 0.85)
          }
          Item {
            id: cameraRotated
            anchors.centerIn: parent
            width: bubble.quarterTurn ? parent.height : parent.width
            height: bubble.quarterTurn ? parent.width : parent.height
            rotation: bubble.rotation
            transform: Scale {
              origin.x: cameraRotated.width / 2
              origin.y: cameraRotated.height / 2
              xScale: bubble.flipHorizontal ? -1 : 1
            }
            VideoOutput {
              id: nativeCameraVideo
              anchors.fill: parent
              fillMode: VideoOutput.PreserveAspectCrop
            }
          }
        }
        Rectangle {
          z: 1
          x: -bubble.borderWidth
          y: -bubble.borderWidth
          width: parent.width + 2 * bubble.borderWidth
          height: parent.height + 2 * bubble.borderWidth
          radius: shadowShape.radius
          color: Qt.rgba(1, 1, 1, 0.7)
          antialiasing: true
        }
      }
    }
  }

  MediaPlayer {
    id: player
    source: root.active ? root.url : ""
    videoOutput: nativeCameraVideo
    autoPlay: root.active
    Component.onCompleted: if (root.active) play()
    onMediaStatusChanged: {
      if (mediaStatus === MediaPlayer.InvalidMedia || mediaStatus === MediaPlayer.EndOfMedia)
        root.videoFailed = true
    }
    onErrorChanged: {
      if (error !== MediaPlayer.NoError && root.active) root.videoFailed = true
    }
  }

  onActiveChanged: {
    if (root.active) {
      root.reloadZoom()
      if (player) player.play()
    } else {
      root.zoom = 1
      if (player) player.stop()
    }
  }
}
