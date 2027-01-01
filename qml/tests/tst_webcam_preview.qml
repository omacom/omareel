import QtQuick
import QtTest
import "../Model.js" as Model

TestCase {
  name: "WebcamPreview"

  function test_parsesTheRecorderPreviewRecord() {
    var preview = Model.parseWebcamPreview(JSON.stringify({
      id: "123-1",
      pid: 123,
      url: "http://127.0.0.1:43210/preview.mjpg",
      monitor: "eDP-2",
      target: { x: 20, y: 30, width: 1440, height: 810 },
      size: 0.18,
      shape: "round",
      radius: 16,
      rotation: 90,
      flipHorizontal: true,
      width: 1080,
      height: 1920,
      position: "bottom-right"
    }))
    verify(preview !== null)
    compare(preview.url, "http://127.0.0.1:43210/preview.mjpg")
    compare(preview.monitor, "eDP-2")
    compare(preview.target, { x: 20, y: 30, width: 1440, height: 810 })
    compare(preview.size, 0.18)
    compare(preview.shape, "round")
    compare(preview.radius, 16)
    compare(preview.rotation, 90)
    compare(preview.flipHorizontal, true)
    compare(preview.sourceWidth, 1080)
    compare(preview.sourceHeight, 1920)
  }

  function test_rejectsBrokenOrRemotePreviewRecords() {
    compare(Model.parseWebcamPreview(""), null)
    compare(Model.parseWebcamPreview("not json"), null)
    compare(Model.parseWebcamPreview('{"url":"http://example.com/live"}'), null)
    compare(Model.parseWebcamPreview('{"url":"http://127.0.0.1:123/x"}'), null)
  }

  function test_mediumBubbleMatchesTheEditorOverlay() {
    var preview = Model.parseWebcamPreview(JSON.stringify({
      url: "http://127.0.0.1:123/preview.mjpg",
      target: { x: 0, y: 0, width: 1440, height: 810 },
      size: 0.25,
      shape: "round",
      radius: 16,
      rotation: 0,
      width: 1920,
      height: 1080
    }))
    var g = Model.webcamGeometry(preview, 1)
    fuzzyCompare(g.ref, 0.75, 0.0001)
    fuzzyCompare(g.borderWidth, 4.5, 0.0001)
    fuzzyCompare(g.bubbleHeight, 202.5, 0.0001)
    fuzzyCompare(g.bubbleWidth, 202.5, 0.0001)
    fuzzyCompare(g.bubbleX, 1440 - 32.85 - 202.5, 0.0001)
    fuzzyCompare(g.bubbleY, 810 - 32.85 - 202.5, 0.0001)
    fuzzyCompare(g.bubbleRadius, 101.25, 0.0001)
    fuzzyCompare(g.outerRadius, 105.75, 0.0001)
    fuzzyCompare(g.shadowX, Math.cos(Math.PI / 4) * 15, 0.0001)
    fuzzyCompare(g.shadowY, Math.sin(Math.PI / 4) * 15, 0.0001)
  }

  function test_rectangleAndZoomShrinkMatchTheEditor() {
    var preview = Model.parseWebcamPreview(JSON.stringify({
      url: "http://127.0.0.1:123/preview.mjpg",
      target: { x: 0, y: 0, width: 1920, height: 1080 },
      size: 0.25,
      shape: "rectangle",
      radius: 16,
      rotation: 0,
      width: 1920,
      height: 1080
    }))
    var g = Model.webcamGeometry(preview, 1.15)
    fuzzyCompare(g.bubbleHeight, 270 * 0.7, 0.0001)
    fuzzyCompare(g.bubbleWidth, 480 * 0.7, 0.0001)
    fuzzyCompare(g.bubbleX, 1920 - 43.8 - 336, 0.0001)
    fuzzyCompare(g.bubbleY, 1080 - 43.8 - 189, 0.0001)
    fuzzyCompare(g.bubbleRadius, 16, 0.0001)
    fuzzyCompare(g.outerRadius, 22, 0.0001)

    preview.flipHorizontal = false
    preview.rotation = 90
    preview.sourceWidth = 1920
    preview.sourceHeight = 1080
    g = Model.webcamGeometry(preview, 1)
    fuzzyCompare(g.targetAspect, 9 / 16, 0.0001)
    fuzzyCompare(g.bubbleWidth, 270 * 9 / 16, 0.0001)
  }

  function test_squareCornerRadiusAndSmallSize() {
    var preview = Model.parseWebcamPreview(JSON.stringify({
      url: "http://127.0.0.1:123/preview.mjpg",
      target: { x: 0, y: 0, width: 1920, height: 1080 },
      size: 0.18,
      shape: "square",
      radius: 22,
      rotation: 0,
      width: 1920,
      height: 1080
    }))
    var g = Model.webcamGeometry(preview, 1)
    fuzzyCompare(g.bubbleHeight, 194.4, 0.0001)
    fuzzyCompare(g.bubbleWidth, 194.4, 0.0001)
    fuzzyCompare(g.bubbleRadius, 22, 0.0001)
    fuzzyCompare(g.outerRadius, 28, 0.0001)
  }
}
