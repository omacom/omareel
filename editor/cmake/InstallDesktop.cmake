# Written by editor/CMakeLists.txt via install(SCRIPT), so CMAKE_INSTALL_PREFIX
# is the install-time prefix and honors `cmake --install --prefix DIR`.
set(template "${CMAKE_CURRENT_LIST_DIR}/../pkg/reel.desktop.in")
set(REEL_EDITOR_EXEC "${CMAKE_INSTALL_PREFIX}/lib/reel/reel-editor")
cmake_path(NORMAL_PATH REEL_EDITOR_EXEC)
# Quote and escape the executable for the desktop entry's Exec key. Prefixes
# can contain spaces and desktop-entry reserved characters.
string(REPLACE "\\" "\\\\" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "\"" "\\\"" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "`" "\\`" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "$" "\\$" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
string(REPLACE "%" "%%" REEL_EDITOR_EXEC "${REEL_EDITOR_EXEC}")
set(destination "$ENV{DESTDIR}${CMAKE_INSTALL_PREFIX}/share/applications/reel.desktop")
file(MAKE_DIRECTORY "$ENV{DESTDIR}${CMAKE_INSTALL_PREFIX}/share/applications")
configure_file("${template}" "${destination}" @ONLY)
