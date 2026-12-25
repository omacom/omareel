cmake_minimum_required(VERSION 3.22)
project(reel VERSION 0.7.0 LANGUAGES C CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
set(CMAKE_AUTOMOC ON)

find_package(Qt6 6.8 REQUIRED COMPONENTS Core Concurrent DBus Gui GuiPrivate Quick QuickControls2 Multimedia OpenGL ShaderTools Svg Test)

# The program logic is Rust (crates/). reel_qt is the one static library linked into C++:
# it carries reel_core, the CXX-Qt objects that expose it to QML, and the C++ in
# crates/reel_qt/cpp that calls into them (the editor's base class and the exporter).
find_package(Corrosion REQUIRED)
include(cmake/CxxQt.cmake)
cxx_qt_import_crate(MANIFEST_PATH ${CMAKE_CURRENT_SOURCE_DIR}/Cargo.toml CRATES reel_qt LOCKED
    QT_MODULES Qt6::Core Qt6::Gui Qt6::Multimedia Qt6::Quick)
target_include_directories(reel_qt INTERFACE ${CMAKE_CURRENT_SOURCE_DIR}/crates/reel_qt/cpp)
find_package(PkgConfig REQUIRED)
option(REEL_BUILD_HYPRLAND_PLUGIN "Build the matching Hyprland capture exclusion plugin" ON)
if(REEL_BUILD_HYPRLAND_PLUGIN)
    pkg_check_modules(HYPRLAND QUIET hyprland)
    if(HYPRLAND_FOUND)
        add_subdirectory(plugin)
    endif()
endif()
qt_standard_project_setup()
qt_policy(SET QTP0004 NEW)

# C++ the Rust code drives: Qt-only pieces such as the editor's players, the export renderer,
# file watchers and font calls. It never calls into Rust, so the static libraries link in one
# direction.
add_library(reel_plumbing STATIC
    src/plumbing/QtShims.cpp
    src/plumbing/ThemeBase.cpp
    src/plumbing/PlaybackDriver.cpp
    src/plumbing/ExportRenderer.cpp
)
target_include_directories(reel_plumbing PUBLIC src/plumbing)
target_link_libraries(reel_plumbing
    PUBLIC Qt6::Core Qt6::Gui Qt6::Multimedia Qt6::Qml Qt6::Quick Qt6::OpenGL)
target_link_libraries(reel_qt INTERFACE reel_plumbing)

add_library(reel_render STATIC)
qt_add_qml_module(reel_ui STATIC
    URI Reel.Ui
    VERSION 1.0
    RESOURCE_PREFIX /qt/qml
    OUTPUT_DIRECTORY ${CMAKE_CURRENT_BINARY_DIR}/Reel/Ui
    QML_FILES
        src/ui/qml/ui/OmButton.qml
        src/ui/qml/ui/OmIconButton.qml
        src/ui/qml/ui/OmButtonGroup.qml
        src/ui/qml/ui/OmToggle.qml
        src/ui/qml/ui/OmSlider.qml
        src/ui/qml/ui/OmTrimHandle.qml
        src/ui/qml/ui/OmSectionHeader.qml
        src/ui/qml/ui/OmHero.qml
        src/ui/qml/ui/OmSeparator.qml
        src/ui/qml/ui/OmDropdown.qml
        src/ui/qml/ui/OmTextField.qml
        src/ui/qml/ui/OmPopupCard.qml
        src/ui/qml/ui/OmListRow.qml
        src/ui/qml/ui/OmConfirm.qml
        src/ui/qml/ui/OmToolTip.qml
        src/ui/qml/ui/OmPopup.qml
        src/ui/qml/ui/OmMenu.qml
        src/ui/qml/ui/OmMenuItem.qml
        src/ui/qml/ui/OmMenuSeparator.qml
        src/ui/qml/ui/OmKeycap.qml
        src/ui/qml/ui/OmSettingRow.qml
        src/ui/qml/ui/OmColorWell.qml
        src/ui/qml/ui/OmEmptyState.qml
        src/ui/qml/ui/OmCountModel.qml
        src/ui/qml/ui/OmLazyToolTip.qml
)
target_link_libraries(reel_ui PUBLIC Qt6::Quick Qt6::QuickControls2)
set_source_files_properties(
    src/ui/qml/Composition.qml
    src/ui/qml/Background.qml
    src/ui/qml/RoundedFrame.qml
    src/ui/qml/CursorOverlay.qml
    src/ui/qml/CursorGlyph.qml
    src/ui/qml/CameraOverlay.qml
    src/ui/qml/BlurredBackdrop.qml
    src/ui/qml/MediaLayer.qml
    src/ui/qml/KeystrokeOverlay.qml
    src/ui/qml/Main.qml
    src/ui/qml/TopBar.qml
    src/ui/qml/PreviewPane.qml
    src/ui/qml/BottomBar.qml
    src/ui/qml/SidePanel.qml
    src/ui/qml/PanelSlider.qml
    src/ui/qml/PanelLabel.qml
    src/ui/qml/PanelHeading.qml
    src/ui/qml/PanelValue.qml
    src/ui/qml/IconToolButton.qml
    src/ui/qml/EditorButton.qml
    src/ui/qml/EditorSlider.qml
    src/ui/qml/EditorSwitch.qml
    src/ui/qml/EditorComboBox.qml
    src/ui/qml/BackgroundPanel.qml
    src/ui/qml/ShapePanel.qml
    src/ui/qml/CursorPanel.qml
    src/ui/qml/ZoomPanel.qml
    src/ui/qml/AudioPanel.qml
    src/ui/qml/ClipPanel.qml
    src/ui/qml/CameraPanel.qml
    src/ui/qml/KeystrokesPanel.qml
    src/ui/qml/ExportDialog.qml
    src/ui/qml/InsertClipDialog.qml
    src/ui/qml/Timeline.qml
    src/ui/qml/ClipTrack.qml
    src/ui/qml/ZoomTrack.qml
    PROPERTIES QT_RESOURCE_ALIAS ""
)
set_source_files_properties(src/ui/qml/Composition.qml PROPERTIES QT_RESOURCE_ALIAS "Composition.qml")
set_source_files_properties(src/ui/qml/Background.qml PROPERTIES QT_RESOURCE_ALIAS "Background.qml")
set_source_files_properties(src/ui/qml/RoundedFrame.qml PROPERTIES QT_RESOURCE_ALIAS "RoundedFrame.qml")
set_source_files_properties(src/ui/qml/CursorOverlay.qml PROPERTIES QT_RESOURCE_ALIAS "CursorOverlay.qml")
set_source_files_properties(src/ui/qml/CursorGlyph.qml PROPERTIES QT_RESOURCE_ALIAS "CursorGlyph.qml")
set_source_files_properties(src/ui/qml/CameraOverlay.qml PROPERTIES QT_RESOURCE_ALIAS "CameraOverlay.qml")
set_source_files_properties(src/ui/qml/BlurredBackdrop.qml PROPERTIES QT_RESOURCE_ALIAS "BlurredBackdrop.qml")
set_source_files_properties(src/ui/qml/MediaLayer.qml PROPERTIES QT_RESOURCE_ALIAS "MediaLayer.qml")
foreach(qml_name IN ITEMS Main TopBar PreviewPane BottomBar SidePanel PanelSlider PanelLabel PanelHeading PanelValue IconToolButton EditorButton EditorSlider EditorSwitch EditorComboBox BackgroundPanel ShapePanel CursorPanel ZoomPanel AudioPanel ClipPanel CameraPanel KeystrokesPanel ExportDialog InsertClipDialog Timeline ClipTrack ZoomTrack Welcome)
    set_source_files_properties(src/ui/qml/${qml_name}.qml PROPERTIES QT_RESOURCE_ALIAS "${qml_name}.qml")
endforeach()
qt_add_qml_module(reel_render
    URI Reel
    VERSION 1.0
    RESOURCE_PREFIX /qt/qml
    OUTPUT_DIRECTORY ${CMAKE_CURRENT_BINARY_DIR}/Reel
    SOURCES
        src/render/FrameSource.h src/render/FrameSource.cpp
        src/render/VideoDecoding.h src/render/VideoDecoding.cpp
        src/ui/PortalFilePicker.h src/ui/PortalFilePicker.cpp
    QML_FILES
        src/ui/qml/Composition.qml
        src/ui/qml/Background.qml
        src/ui/qml/RoundedFrame.qml
        src/ui/qml/CursorOverlay.qml
        src/ui/qml/CursorGlyph.qml
        src/ui/qml/CameraOverlay.qml
        src/ui/qml/BlurredBackdrop.qml
        src/ui/qml/MediaLayer.qml
        src/ui/qml/KeystrokeOverlay.qml
        src/ui/qml/Main.qml
        src/ui/qml/TopBar.qml
        src/ui/qml/PreviewPane.qml
        src/ui/qml/BottomBar.qml
        src/ui/qml/SidePanel.qml
        src/ui/qml/PanelSlider.qml
        src/ui/qml/PanelLabel.qml
        src/ui/qml/PanelHeading.qml
        src/ui/qml/PanelValue.qml
        src/ui/qml/IconToolButton.qml
        src/ui/qml/EditorButton.qml
        src/ui/qml/EditorSlider.qml
        src/ui/qml/EditorSwitch.qml
        src/ui/qml/EditorComboBox.qml
        src/ui/qml/BackgroundPanel.qml
        src/ui/qml/ShapePanel.qml
        src/ui/qml/CursorPanel.qml
        src/ui/qml/ZoomPanel.qml
        src/ui/qml/AudioPanel.qml
        src/ui/qml/ClipPanel.qml
        src/ui/qml/CameraPanel.qml
        src/ui/qml/KeystrokesPanel.qml
        src/ui/qml/ExportDialog.qml
        src/ui/qml/InsertClipDialog.qml
        src/ui/qml/Timeline.qml
        src/ui/qml/ClipTrack.qml
        src/ui/qml/ZoomTrack.qml
        src/ui/qml/Welcome.qml
)
# FrameSource's YUV node converts the export's frames on the GPU.
qt_add_shaders(reel_render "reel_shaders"
    BATCHABLE
    PREFIX "/reel/shaders"
    BASE src/render/shaders
    FILES src/render/shaders/yuv.vert src/render/shaders/yuv.frag
)
qt_add_resources(reel_render "reel_assets"
    PREFIX "/reel"
    FILES
        assets/cursors/arrow.svg assets/cursors/arrow-dark.svg assets/cursors/pointer.svg
        assets/gradients.json
        assets/icons/lucide/undo-2.svg assets/icons/lucide/redo-2.svg
        assets/icons/lucide/palette.svg assets/icons/lucide/square.svg
        assets/icons/lucide/mouse-pointer-2.svg assets/icons/lucide/zoom-in.svg
        assets/icons/lucide/zoom-out.svg
        assets/icons/lucide/film.svg assets/icons/lucide/camera.svg assets/icons/lucide/volume-2.svg
        assets/icons/lucide/play.svg assets/icons/lucide/pause.svg
        assets/icons/lucide/skip-back.svg assets/icons/lucide/skip-forward.svg
        assets/icons/lucide/scissors.svg assets/icons/lucide/crop.svg assets/icons/lucide/image.svg
        assets/icons/lucide/monitor.svg assets/icons/lucide/app-window.svg assets/icons/lucide/scan.svg
        assets/icons/lucide/save.svg assets/icons/lucide/download.svg assets/icons/lucide/x.svg
        assets/icons/lucide/check.svg assets/icons/lucide/plus.svg assets/icons/lucide/chevron-down.svg
        assets/icons/lucide/folder-open.svg assets/icons/lucide/settings-2.svg
        assets/icons/lucide/video.svg assets/icons/lucide/mic.svg assets/icons/lucide/mic-off.svg
        assets/icons/lucide/rotate-cw.svg assets/icons/lucide/flip-horizontal-2.svg
        assets/icons/lucide/circle.svg assets/icons/lucide/square-dashed.svg
        assets/icons/lucide/layers.svg
        assets/icons/lucide/keyboard.svg
        assets/icons/lucide/eye.svg assets/icons/lucide/eye-off.svg assets/icons/lucide/trash-2.svg
        assets/icons/lucide/video-off.svg assets/icons/lucide/volume-x.svg
        assets/icons/lucide/sparkles.svg
        assets/icons/reel.svg
        assets/fonts/Inter-Regular.ttf assets/fonts/Inter-Medium.ttf
        assets/fonts/Inter-SemiBold.ttf assets/fonts/Inter-Bold.ttf
        assets/sounds/click.wav
)
target_include_directories(reel_render PUBLIC src src/render PRIVATE src/ui)
target_link_libraries(reel_render PUBLIC reel_qt reel_ui Qt6::Concurrent Qt6::DBus Qt6::Quick Qt6::QuickControls2 Qt6::Multimedia Qt6::OpenGL Qt6::Svg
    PRIVATE Qt6::GuiPrivate)

# The Qt editor is its own executable; the `reel` name belongs to the recorder CLI.
qt_add_executable(reel-editor src/main.cpp)
target_link_libraries(reel-editor PRIVATE reel_render reel_qt Qt6::Quick Qt6::Multimedia Qt6::GuiPrivate)
target_compile_definitions(reel-editor PRIVATE REEL_VERSION="${PROJECT_VERSION}")

include(CTest)
if(BUILD_TESTING)
    qt_add_executable(test_exporter_smoke tests/test_exporter_smoke.cpp)
    target_link_libraries(test_exporter_smoke PRIVATE reel_render Qt6::Test)
    add_test(NAME exporter_smoke COMMAND test_exporter_smoke)
    qt_add_executable(test_editor tests/test_editor.cpp)
    target_link_libraries(test_editor PRIVATE reel_render Qt6::Test)
    add_test(NAME editor COMMAND test_editor)
    qt_add_executable(test_portal_file_picker tests/test_portal_file_picker.cpp)
    target_link_libraries(test_portal_file_picker PRIVATE reel_render Qt6::Test)
    add_test(NAME portal_file_picker COMMAND test_portal_file_picker)
    # The Rust crates' own tests. reel_qt is left out: it only links inside a Qt binary.
    set(REEL_CARGO_TEST ${CMAKE_COMMAND} -E env CARGO_TARGET_DIR=${CMAKE_BINARY_DIR}/cargo/test
        ${Rust_CARGO} test --locked --workspace --exclude reel_qt --quiet)
    add_custom_target(reel_rust_tests ALL COMMAND ${REEL_CARGO_TEST} --no-run
        WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR} USES_TERMINAL VERBATIM)
    add_test(NAME rust COMMAND ${REEL_CARGO_TEST} WORKING_DIRECTORY ${CMAKE_CURRENT_SOURCE_DIR})
    # The capture exclusion plugin's own function hook, which only aarch64 uses.
    if(CMAKE_SYSTEM_PROCESSOR MATCHES "^(aarch64|arm64)$")
        add_executable(test_arm64hook plugin/test_arm64hook.cpp)
        add_test(NAME arm64hook COMMAND test_arm64hook)
    endif()
endif()

set(REEL_EDITOR_EXEC "${CMAKE_INSTALL_PREFIX}/lib/reel/reel-editor")
cmake_path(NORMAL_PATH REEL_EDITOR_EXEC)
# Quote and escape the executable for the desktop entry's Exec key. Prefixes
# can contain spaces and desktop-entry reserved characters.
string(REPLACE "\\" "\\\\" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "\"" "\\\"" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "`" "\\`" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "$" "\\$" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "%" "%%" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
configure_file(pkg/reel.desktop.in "${CMAKE_CURRENT_BINARY_DIR}/reel.desktop" @ONLY)
install(TARGETS reel-editor RUNTIME DESTINATION lib/reel)
install(FILES "${CMAKE_CURRENT_BINARY_DIR}/reel.desktop" DESTINATION share/applications)
install(FILES pkg/reel.svg DESTINATION share/icons/hicolor/scalable/apps)
foreach(icon_size IN ITEMS 16 32 48 64 128 256 512)
    install(FILES pkg/icons/reel-${icon_size}.png
            DESTINATION share/icons/hicolor/${icon_size}x${icon_size}/apps
            RENAME reel.png)
endforeach()
