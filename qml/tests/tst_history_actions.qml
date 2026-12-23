import QtQuick
import QtTest
import "../Model.js" as Model

TestCase {
  name: "HistoryActions"

  function test_playsTheTakeThroughReelPlay() {
    compare(Model.playCommand("/videos/reel.mp4"), [
      "reel", "play", "/videos/reel.mp4"
    ])
  }

  function test_playIgnoresRowsWithoutAPath() {
    compare(Model.playCommand(""), [])
    compare(Model.playCommand(null), [])
  }

  // Every take is a .reel bundle; Enter plays its saved video. A bundle with no
  // rendered video yet is routed to the editor through needsRender().
  function test_aBundlePlaysItsSavedVideo() {
    compare(Model.playCommand("/videos/Recording.reel"), [
      "reel", "play", "/videos/Recording.reel"
    ])
  }

  function test_onlyUnrenderedBundlesNeedTheEditor() {
    compare(Model.needsRender({ path: "/videos/Recording.reel", video: "" }), true)
    compare(Model.needsRender({ path: "/videos/Recording.reel" }), true)
    compare(Model.needsRender({
      path: "/videos/Recording.reel", video: "/videos/Recording.mp4"
    }), false)
    compare(Model.needsRender({ path: "/videos/Recording.mp4", video: "/videos/Recording.mp4" }), false)
    compare(Model.needsRender({}), false)
    compare(Model.needsRender(null), false)
  }

  function test_savingRowShowsThePublishedName() {
    compare(Model.savingTitle("/videos/reel-2026-11-06_17-00-00.capture.mp4"),
      "reel-2026-11-06_17-00-00.mp4")
    compare(Model.savingTitle("/videos/reel-2026-11-06_17-00-00.mp4"),
      "reel-2026-11-06_17-00-00.mp4")
    compare(Model.publishedPath("/videos/reel-2026-11-06_17-00-00.capture.mp4"),
      "/videos/reel-2026-11-06_17-00-00.mp4")
    compare(Model.publishedPath(""), "")
    compare(Model.savingTitle(""), "Saving take")
    compare(Model.savingTitle(null), "Saving take")
  }

  function test_savingPlaceholderWaitsForThePublishedTake() {
    var path = "/videos/reel-2026-11-06_17-00-00.mp4"
    var take = { path: path, preview: "/previews/reel.jpg" }
    // A stale refresh with no take, or a different row count, must not release
    // the placeholder: only the published path is proof the take landed.
    compare(Model.savingLanded([], path), false)
    compare(Model.savingLanded([{ path: "/videos/older.mp4" }], path), false)
    compare(Model.savingLanded([take], path), true)
    compare(Model.savingLanded([take, { path: "/videos/older.mp4" }], path), true)
    compare(Model.savingLanded([take], ""), false)
    compare(Model.savingLanded(null, path), false)
  }

  function test_saveJobsKeepExportMetadata() {
    var exports = Model.saves({
      saves: [
        { id: "e", kind: "export", preset: "vertical", output: "/videos/a.vertical.mp4" },
        { id: "s", file: "/videos/b.capture.mp4", output: "/videos/b.mp4" }
      ]
    })
    compare(exports[0].kind, "export")
    compare(exports[0].preset, "vertical")
    compare(exports[1].kind, "save")
    compare(exports[1].preset, "")
  }

  function test_saveJobsAreIndependentOfTheRecordingState() {
    var jobs = Model.saves({
      status: "recording",
      saves: [
        { id: "a", file: "/videos/a.capture.mp4", output: "/videos/a.mp4", startedAt: 5 },
        { id: "b-output-only", output: "/videos/b.mp4" },
        { id: "empty" }
      ]
    })
    compare(jobs.length, 2)
    compare(jobs[0].output, "/videos/a.mp4")
    compare(jobs[1].output, "/videos/b.mp4")
    compare(Model.isSaving({ status: "recording", saves: jobs }), true)
    compare(Model.isSaving({ status: "idle", saves: [] }), false)
    compare(Model.isSaving({ status: "finalizing" }), true)
  }

  function test_takeStemDropsOnlyTheExtension() {
    compare(Model.takeStem("/videos/reel-2026-11-06_17-00-00.mp4"),
      "reel-2026-11-06_17-00-00")
    compare(Model.takeStem("/videos/demo.mp4"), "demo")
    compare(Model.takeStem("/videos/no-extension"), "no-extension")
    compare(Model.takeStem(".hidden"), ".hidden")
    compare(Model.takeStem(""), "")
    compare(Model.takeStem(null), "")
  }

  function test_renamedPathKeepsTheExtension() {
    compare(Model.renamedPath("/videos/old.mp4", "demo"), "/videos/demo.mp4")
    compare(Model.renamedPath("/videos/old.mp4", "demo.mp4"), "/videos/demo.mp4")
    compare(Model.renamedPath("/videos/old.mp4", "demo.MP4"), "/videos/demo.mp4")
    compare(Model.renamedPath("/videos/old.mkv", "demo"), "/videos/demo.mkv")
    compare(Model.renamedPath("/videos/old.mp4", "  demo  "), "/videos/demo.mp4")
    compare(Model.renamedPath("/videos/old.mp4", ""), "/videos/old.mp4")
    compare(Model.renamedPath("", "demo"), "")
  }

  function test_withPathOnlyChangesTheDisplayedPath() {
    var row = { path: "/videos/old.mp4", preview: "/previews/old.jpg", duration: 4 }
    var renamed = Model.withPath(row, "/videos/demo.mp4")
    compare(renamed.path, "/videos/demo.mp4")
    compare(renamed.preview, "/previews/old.jpg")
    compare(renamed.duration, 4)
    compare(row.path, "/videos/old.mp4")
  }

  function test_visibleRecentsAppliesRenamesAndHidesPendingTrash() {
    var rows = [
      { path: "/videos/a.mp4", preview: "/previews/a.jpg" },
      { path: "/videos/b.mp4" },
      { path: "/videos/c.mp4" }
    ]
    var out = Model.visibleRecents(rows,
      { "/videos/b.mp4": true },
      { "/videos/a.mp4": "/videos/demo.mp4" })
    compare(out.length, 2)
    compare(out[0].path, "/videos/demo.mp4")
    compare(out[0].preview, "/previews/a.jpg")
    compare(out[1].path, "/videos/c.mp4")
    compare(rows[0].path, "/videos/a.mp4")
  }
}
