import QtQuick
import QtTest
import "../Model.js" as Model

TestCase {
  name: "PanelModel"

  function test_scaledRadiusRespectsSharpMode() {
    compare(Model.scaledRadius(0, 4), 0)
    compare(Model.scaledRadius(-1, 4), 0)
    compare(Model.scaledRadius(0, 8), 0)
    compare(Model.scaledRadius(4, 4), 2)
    compare(Model.scaledRadius(8, 4), 4)
    compare(Model.scaledRadius(14, 4), 4)
  }

  function test_pillRadiusFollowsCornerRadius() {
    compare(Model.pillRadius(0, 16), 0)
    compare(Model.pillRadius(0, 22), 0)
    compare(Model.pillRadius(4, 16), 4)
    compare(Model.pillRadius(6, 16), 8)
    compare(Model.pillRadius(10, 16), 8)
    compare(Model.pillRadius(10, 22), 11)
    compare(Model.pillRadius(8, 12), 6)
  }

  function test_groupBySectionPreservesFlatIndices() {
    var rows = [
      { key: "desktopAudio", section: "Audio" },
      { key: "microphoneAudio" },
      { key: "fps", section: "Video" },
      { key: "quality" }
    ]
    var groups = Model.groupBySection(rows)
    compare(groups.length, 2)
    compare(groups[0].section, "Audio")
    compare(groups[0].rows.length, 2)
    compare(groups[0].rows[0].flatIndex, 0)
    compare(groups[0].rows[1].flatIndex, 1)
    compare(groups[1].section, "Video")
    compare(groups[1].rows.length, 2)
    compare(groups[1].rows[0].flatIndex, 2)
    compare(groups[1].rows[1].flatIndex, 3)
  }

  function test_groupBySectionHandlesEmpty() {
    compare(Model.groupBySection([]), [])
    compare(Model.groupBySection(null), [])
  }

  function test_replayLengthUsesPresetsAndCustomSeconds() {
    compare(Model.replaySeconds("30", 45), 30)
    compare(Model.replaySeconds("60", 45), 60)
    compare(Model.replaySeconds("custom", 45), 45)
    compare(Model.replaySeconds("custom", 1), 2)
    compare(Model.replaySeconds("custom", 99999), 3600)
    compare(Model.replayLengthLabel("60", 0), "1m")
    compare(Model.replayLengthLabel("custom", 90), "90s")
    compare(Model.replayLengthLabel("30", 0), "30s")
  }

  function test_replayFramesDefaultFollowsRecordingUnlessPinned() {
    compare(Model.replayFramesValue(0), "default")
    compare(Model.replayFramesValue("0"), "default")
    compare(Model.replayFramesValue(30), "30")
    compare(Model.replayFramesValue("120"), "120")
    compare(Model.replayFramesValue(24), "default")
    compare(Model.replayFramesNumber("default", 60), 60)
    compare(Model.replayFramesNumber("default", 120), 120)
    compare(Model.replayFramesNumber("30", 60), 30)
    compare(Model.replayFramesLabel("default", 60), "Default (60 fps)")
    compare(Model.replayFramesLabel("30", 60), "30 fps")
  }

  function test_replayCustomSecondsOnlyAcceptsTheRange() {
    compare(Model.parseReplaySeconds("45").ok, true)
    compare(Model.parseReplaySeconds("45").value, 45)
    compare(Model.parseReplaySeconds(" 7 ").value, 7)
    compare(Model.parseReplaySeconds("1").ok, false)
    compare(Model.parseReplaySeconds("3601").ok, false)
    compare(Model.parseReplaySeconds("12s").ok, false)
    compare(Model.parseReplaySeconds("").ok, false)
  }

  function test_settingsPatchReportsOnlyChangedShellValues() {
    compare(Model.settingsPatch(
      { id: "reel", outputDir: "/old", exportQuality: "social" },
      { id: "reel", outputDir: "/new", exportQuality: "social" }
    ), { outputDir: "/new" })
    compare(Model.settingsPatch(
      { outputDir: "/same", exportQuality: "studio" },
      { outputDir: "/same", exportQuality: "studio" }
    ), null)
    var patch = Model.settingsPatch(
      { outputDir: "/old" },
      { outputDir: "", exportQuality: "studio" }
    )
    compare(patch.outputDir, "")
    compare(patch.exportQuality, "studio")
  }

  function test_settingsBootstrapKeepsOldShellValuesOnlyWhenEngineIsEmpty() {
    compare(Model.settingsBootstrap(
      { id: "reel", outputDir: "/custom/takes", exportQuality: "studio" },
      { outputDir: "", exportQuality: "" }
    ), { outputDir: "/custom/takes", exportQuality: "studio" })
    compare(Model.settingsBootstrap(
      { id: "reel", outputDir: "/old", exportQuality: "social" },
      { outputDir: "/new", exportQuality: "studio" }
    ), null)
    compare(Model.settingsBootstrap(
      { id: "reel", outputDir: "/old", exportQuality: "" },
      { outputDir: "", exportQuality: "studio" }
    ), { outputDir: "/old" })
    compare(Model.settingsBootstrap(
      { id: "reel", outputDir: "", exportQuality: "" },
      { outputDir: "", exportQuality: "" }
    ), null)
  }

  function test_truthyReadsStoredSwitchValues() {
    compare(Model.truthy(true), true)
    compare(Model.truthy(false), false)
    compare(Model.truthy("on"), true)
    compare(Model.truthy("off"), false)
    compare(Model.truthy("true"), true)
    compare(Model.truthy("false"), false)
    compare(Model.truthy("1"), true)
    compare(Model.truthy("0"), false)
    compare(Model.truthy(""), false)
    compare(Model.truthy(null), false)
  }

  function test_nextEnabledIndexSkipsDisabledRows() {
    var rows = [
      { key: "desktopAudio" },
      { key: "microphoneAudio" },
      { key: "fps" },
      { key: "quality" }
    ]
    var disabled = { fps: true }
    compare(Model.nextEnabledIndex(rows, 1, 1, disabled), 3)
    compare(Model.nextEnabledIndex(rows, 3, -1, disabled), 1)
    compare(Model.nextEnabledIndex(rows, 0, -1, disabled), -1)
    compare(Model.nextEnabledIndex(rows, 3, 1, disabled), -1)
    compare(Model.nextEnabledIndex(rows, 1, 1, {}), 2)
  }
}
