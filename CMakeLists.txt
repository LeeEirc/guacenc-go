cmake_minimum_required(VERSION 3.24)
if(NOT DEFINED CMAKE_TOOLCHAIN_FILE)
    set(CMAKE_TOOLCHAIN_FILE "${CMAKE_CURRENT_SOURCE_DIR}/cmake/zig.cmake" CACHE FILEPATH "")
endif()
# Each target builds its dependencies locally; no dependency package is imported.
set(GUACENC_DEPS_PREFIX "${CMAKE_CURRENT_BINARY_DIR}/deps/install")
set(GUACENC_VERSION "0.0.8" CACHE STRING "Application version for release packages")
project(guacenc VERSION ${GUACENC_VERSION} LANGUAGES C)
include(GNUInstallDirs)
include(CTest)
if(NOT CMAKE_HOST_SYSTEM_NAME STREQUAL "Linux")
    message(FATAL_ERROR "This cross-build configuration requires a Linux host")
endif()
set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)
set(GUACENC_JOBS 4 CACHE STRING "Parallel jobs in dependency builds")
set(GUACENC_DIST_DIR "${CMAKE_SOURCE_DIR}/dist" CACHE PATH "Executable and release output directory")
option(GUACENC_BUILD_EXAMPLE "Build the standalone C ABI example" OFF)
find_program(GUACENC_GO go REQUIRED)
file(READ "${CMAKE_SOURCE_DIR}/libguacenc/deps.lock.json" _lock)
set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${CMAKE_SOURCE_DIR}/libguacenc/deps.lock.json")
string(JSON _zig_version GET "${_lock}" zig)
string(JSON _go_version GET "${_lock}" go)
execute_process(COMMAND "${GUACENC_ZIG}" version OUTPUT_VARIABLE _zig_actual OUTPUT_STRIP_TRAILING_WHITESPACE COMMAND_ERROR_IS_FATAL ANY)
execute_process(COMMAND "${GUACENC_GO}" env GOVERSION OUTPUT_VARIABLE _go_actual OUTPUT_STRIP_TRAILING_WHITESPACE COMMAND_ERROR_IS_FATAL ANY)
if(NOT _zig_actual STREQUAL _zig_version OR NOT _go_actual STREQUAL "go${_go_version}")
    message(FATAL_ERROR "Required Go ${_go_version} / Zig ${_zig_version}; found ${_go_actual} / ${_zig_actual}. Install mise.toml tools.")
endif()
# Keep downloaded third-party Go files out of recursive project commands.
file(CONFIGURE OUTPUT "${CMAKE_BINARY_DIR}/go.mod" CONTENT "module guacenc-build-cache\n\ngo ${_go_version}\n" @ONLY)
file(MAKE_DIRECTORY "${GUACENC_DEPS_PREFIX}/include" "${GUACENC_DEPS_PREFIX}/include/cairo" "${GUACENC_DEPS_PREFIX}/include/pixman-1")
set(GUACENC_MESON_CROSS_FILE "${CMAKE_BINARY_DIR}/meson.cross")
file(CONFIGURE OUTPUT "${GUACENC_MESON_CROSS_FILE}" CONTENT "[binaries]\nc = '${GUACENC_CC}'\ncpp = '${GUACENC_CXX}'\nar = '${GUACENC_AR}'\npkg-config = 'pkg-config'\n[host_machine]\nsystem = '${GUACENC_GOOS}'\ncpu_family = '${GUACENC_PROCESSOR}'\ncpu = '${GUACENC_PROCESSOR}'\nendian = 'little'\n[properties]\nneeds_exe_wrapper = true\npkg_config_libdir = '${GUACENC_DEPS_PREFIX}/lib/pkgconfig'\n" @ONLY)
include(cmake/Dependencies.cmake)
foreach(dep cairo pixman-1 png jpeg webp z)
    add_library(native_${dep} STATIC IMPORTED)
    set_target_properties(native_${dep} PROPERTIES IMPORTED_LOCATION "${GUACENC_DEPS_PREFIX}/lib/lib${dep}.a")
endforeach()
set(UPSTREAM "${CMAKE_SOURCE_DIR}/libguacenc/vendor/guacamole")
file(GLOB UPSTREAM_SOURCES CONFIGURE_DEPENDS "${UPSTREAM}/src/guacenc/*.c" "${UPSTREAM}/src/libguac/*.c")
# Use a decoder that returns JPEG errors to the caller instead of exiting.
list(REMOVE_ITEM UPSTREAM_SOURCES "${UPSTREAM}/src/guacenc/jpeg.c")
if(WIN32)
    list(REMOVE_ITEM UPSTREAM_SOURCES "${UPSTREAM}/src/libguac/wait-fd.c")
    list(APPEND UPSTREAM_SOURCES "${CMAKE_SOURCE_DIR}/libguacenc/platform-windows.c")
endif()
set(renderer_sources libguacenc/renderer.c libguacenc/recording-reader.c libguacenc/seek-cache.c
    libguacenc/display-snapshot.c libguacenc/jpeg.c ${UPSTREAM_SOURCES})
add_library(guacenc STATIC ${renderer_sources})
set_source_files_properties(${renderer_sources} PROPERTIES OBJECT_DEPENDS "${GUACENC_CC}")
add_dependencies(guacenc guacenc_deps)
set_target_properties(guacenc PROPERTIES POSITION_INDEPENDENT_CODE ON C_VISIBILITY_PRESET hidden
    ARCHIVE_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/lib")
target_include_directories(guacenc PRIVATE "${UPSTREAM}/src/libguac"
    "${GUACENC_DEPS_PREFIX}/include" "${GUACENC_DEPS_PREFIX}/include/cairo" "${GUACENC_DEPS_PREFIX}/include/pixman-1")
target_include_directories(guacenc PUBLIC "${CMAKE_SOURCE_DIR}/libguacenc/include")
target_compile_options(guacenc PRIVATE -fwrapv -iquote "${UPSTREAM}/src/guacenc")
if(WIN32)
    target_compile_definitions(guacenc PRIVATE CAIRO_WIN32_STATIC_BUILD)
endif()
target_link_libraries(guacenc PUBLIC native_cairo native_pixman-1 native_png native_jpeg native_webp native_z m pthread)
add_custom_target(native DEPENDS guacenc)
if(GUACENC_BUILD_EXAMPLE)
    add_executable(guacenc_example libguacenc/example.c)
    target_link_libraries(guacenc_example PRIVATE guacenc)
    if(NOT APPLE)
        target_link_options(guacenc_example PRIVATE -static)
    endif()
endif()
if(WIN32)
    set(GUACENC_EXE_SUFFIX .exe)
endif()
set(GUACENC_OUTPUT "${GUACENC_DIST_DIR}/guacenc-${GUACENC_TARGET}${GUACENC_EXE_SUFFIX}")
configure_file(cmake/Go.cmake.in "${CMAKE_BINARY_DIR}/Go.cmake" @ONLY)
add_custom_target(cli ALL COMMAND "${CMAKE_COMMAND}" -DACTION=build -P "${CMAKE_BINARY_DIR}/Go.cmake"
    DEPENDS guacenc BYPRODUCTS "${GUACENC_OUTPUT}" WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}" VERBATIM)
# The NSGo window uses the native OS backend. Its separate Go module is built
# with cgo disabled, alongside the Zig/cgo renderer for the same target.
option(GUACENC_BUNDLE_FFMPEG "Build and bundle the H.264 encoder with CLI and desktop packages" ON)
set(GUACENC_DESKTOP_FFMPEG "" CACHE FILEPATH "Optional redistributable FFmpeg binary for this target's packages")
set(GUACENC_DESKTOP_FFMPEG_NOTICES "" CACHE PATH "License and distribution notices for the bundled FFmpeg build")
include(cmake/FFmpeg.cmake)
configure_file(cmake/Desktop.cmake.in "${CMAKE_BINARY_DIR}/Desktop.cmake" @ONLY)
add_custom_target(desktop
    COMMAND "${CMAKE_COMMAND}" -P "${CMAKE_BINARY_DIR}/Desktop.cmake"
    DEPENDS cli desktop-ffmpeg WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}/desktop" USES_TERMINAL VERBATIM)
add_custom_target(check COMMAND "${CMAKE_COMMAND}" -DACTION=test -P "${CMAKE_BINARY_DIR}/Go.cmake" DEPENDS cli USES_TERMINAL)
add_custom_target(test-binaries COMMAND "${CMAKE_COMMAND}" -DACTION=test-binaries -P "${CMAKE_BINARY_DIR}/Go.cmake" DEPENDS guacenc USES_TERMINAL)
if(BUILD_TESTING)
    add_test(NAME go-tests COMMAND "${CMAKE_COMMAND}" -DACTION=test -P "${CMAKE_BINARY_DIR}/Go.cmake")
endif()
install(PROGRAMS "${GUACENC_OUTPUT}" DESTINATION "${CMAKE_INSTALL_BINDIR}" RENAME "guacenc${GUACENC_EXE_SUFFIX}")
install(DIRECTORY "${GUACENC_DEPS_PREFIX}/licenses/" DESTINATION "${CMAKE_INSTALL_DATADIR}/licenses/guacenc")
install(FILES LICENSE DESTINATION "${CMAKE_INSTALL_DATADIR}/licenses/guacenc/project")
install(FILES "${UPSTREAM}/LICENSE" "${UPSTREAM}/NOTICE" "${UPSTREAM}/upstream.json"
    DESTINATION "${CMAKE_INSTALL_DATADIR}/licenses/guacenc/guacamole")
if(GUACENC_DESKTOP_FFMPEG)
    # A CLI-only build supports cmake --install immediately. The release target
    # builds the encoder and adds its install component to the same archive.
    install(PROGRAMS "${GUACENC_DESKTOP_FFMPEG}" DESTINATION "${CMAKE_INSTALL_BINDIR}"
        RENAME "guacenc-ffmpeg${GUACENC_EXE_SUFFIX}" COMPONENT CLIEncoder EXCLUDE_FROM_ALL)
    if(GUACENC_DESKTOP_FFMPEG_NOTICES)
        install(DIRECTORY "${GUACENC_DESKTOP_FFMPEG_NOTICES}/" DESTINATION "${CMAKE_INSTALL_DATADIR}/licenses/guacenc/ffmpeg"
            COMPONENT CLIEncoder EXCLUDE_FROM_ALL)
    endif()
    set(CPACK_INSTALL_CMAKE_PROJECTS
        "${CMAKE_BINARY_DIR};${PROJECT_NAME};ALL;/"
        "${CMAKE_BINARY_DIR};${PROJECT_NAME};CLIEncoder;/")
endif()
set(CPACK_GENERATOR TGZ)
set(CPACK_PACKAGE_FILE_NAME "guacenc-${GUACENC_TARGET}")
set(CPACK_PACKAGE_DIRECTORY "${CMAKE_BINARY_DIR}/packages")
set(CPACK_INCLUDE_TOPLEVEL_DIRECTORY OFF)
set(CPACK_PACKAGE_CHECKSUM SHA256)
include(CPack)
set(_release_archive "guacenc-${GUACENC_TARGET}.tar.gz")
add_custom_target(release COMMAND "${CMAKE_CPACK_COMMAND}" --config "${CMAKE_BINARY_DIR}/CPackConfig.cmake"
    COMMAND "${CMAKE_COMMAND}" -E make_directory "${GUACENC_DIST_DIR}"
    COMMAND "${CMAKE_COMMAND}" -E copy_if_different
        "${CPACK_PACKAGE_DIRECTORY}/${_release_archive}"
        "${CPACK_PACKAGE_DIRECTORY}/${_release_archive}.sha256"
        "${GUACENC_DIST_DIR}/"
    BYPRODUCTS "${GUACENC_DIST_DIR}/${_release_archive}"
        "${GUACENC_DIST_DIR}/${_release_archive}.sha256"
    DEPENDS cli desktop-ffmpeg VERBATIM)
message(STATUS "Cross target: ${GUACENC_TARGET} (${GUACENC_ZIG_TARGET}); output: ${GUACENC_OUTPUT}")
