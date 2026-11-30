# Build the desktop encoder separately from the CLI and its renderer.
include(ExternalProject)
add_custom_target(desktop-ffmpeg)
if(GUACENC_DESKTOP_FFMPEG OR NOT GUACENC_BUNDLE_FFMPEG)
    return()
endif()

set(_encoder_root "${CMAKE_BINARY_DIR}/encoder")
set(_encoder_prefix "${_encoder_root}/install")
set(_encoder_source "${CMAKE_CURRENT_LIST_DIR}")
set(GUACENC_DESKTOP_FFMPEG "${_encoder_prefix}/bin/ffmpeg${GUACENC_EXE_SUFFIX}")
set(GUACENC_DESKTOP_FFMPEG_NOTICES "${_encoder_root}/notices")

set(_x264_url "https://codeload.github.com/mirror/x264/tar.gz/31e19f92f00c7003fa115047ce50978bc98c3a0d")
set(_x264_archive "x264-31e19f9.tar.gz")
set(_x264_hash d053c9d86988d6bc78237ca5205865c5ddf99c98ef4cd9927eec8f6d388f6dd9)
set(_ffmpeg_url "https://ffmpeg.org/releases/ffmpeg-7.1.5.tar.xz")
set(_ffmpeg_archive "ffmpeg-7.1.5.tar.xz")
set(_ffmpeg_hash de668509caf9e35e3cd162473441fdb29538c6d96ed080292b3cf9e6fc5d558f)

if(GUACENC_GOOS STREQUAL "darwin")
    set(_encoder_os darwin)
    # FFmpeg probes C symbol mangling by inspecting a target object. GNU nm
    # on Linux cannot read Mach-O and silently picks the wrong ASM prefix.
    find_program(GUACENC_LLVM_NM NAMES llvm-nm REQUIRED)
    set(_encoder_nm "--nm=${GUACENC_LLVM_NM}")
    set(_ffmpeg_patch PATCH_COMMAND "${CMAKE_COMMAND}" "-DSOURCE_DIR=<SOURCE_DIR>" -P "${_encoder_source}/PatchFFmpegDarwin.cmake")
    set(_encoder_host "${GUACENC_PROCESSOR}-apple-darwin")
    set(_link_flags "")
elseif(GUACENC_GOOS STREQUAL "windows")
    set(_encoder_os mingw32)
    if(GUACENC_GOARCH STREQUAL "amd64")
        set(_ffmpeg_patch PATCH_COMMAND "${CMAKE_COMMAND}" "-DSOURCE_DIR=<SOURCE_DIR>" -P "${_encoder_source}/PatchFFmpegWindows.cmake")
    endif()
    set(_encoder_host "${GUACENC_PROCESSOR}-w64-mingw32")
    set(_link_flags --extra-ldflags=-static)
else()
    set(_encoder_os linux)
    set(_encoder_host "${GUACENC_PROCESSOR}-linux-musl")
    set(_link_flags --extra-ldflags=-static)
endif()

# GNU Make drives both upstream builds even when Ninja drives the project.
set(_make make)
# Honor a preseeded download cache (including an offline source bundle).
# Concurrent cold builds for different targets must not write the same file.
foreach(_lib x264 ffmpeg)
    set(_${_lib}_cache "${GUACENC_DOWNLOAD_CACHE}")
    if(NOT EXISTS "${GUACENC_DOWNLOAD_CACHE}/${_${_lib}_archive}")
        set(_${_lib}_cache "${GUACENC_DOWNLOAD_CACHE}/${GUACENC_TARGET}")
    endif()
endforeach()
set(_common EXCLUDE_FROM_ALL TRUE DOWNLOAD_EXTRACT_TIMESTAMP TRUE TLS_VERIFY TRUE)
set(_encoder_env "${CMAKE_COMMAND}" -E env LC_ALL=C SOURCE_DATE_EPOCH=0
    "PKG_CONFIG_LIBDIR=${_encoder_prefix}/lib/pkgconfig" "PKG_CONFIG_PATH=")
ExternalProject_Add(encoder-x264 ${_common}
    PREFIX "${_encoder_root}/x264" DOWNLOAD_DIR "${_x264_cache}"
    URL "${_x264_url}" URL_HASH "SHA256=${_x264_hash}" DOWNLOAD_NAME "${_x264_archive}"
    CONFIGURE_COMMAND ${_encoder_env} "CC=${GUACENC_CC}" "AR=${GUACENC_AR}" "RANLIB=${GUACENC_RANLIB}"
        <SOURCE_DIR>/configure "--prefix=${_encoder_prefix}" "--host=${_encoder_host}"
        --enable-static --enable-pic --disable-cli --disable-opencl --bit-depth=8 --chroma-format=420
    BUILD_COMMAND ${_make} "-j${GUACENC_JOBS}"
    INSTALL_COMMAND ${_make} install-lib-static
    BUILD_BYPRODUCTS "${_encoder_prefix}/lib/libx264.a")

ExternalProject_Add(encoder-ffmpeg ${_common} ${_ffmpeg_patch}
    DEPENDS encoder-x264 PREFIX "${_encoder_root}/ffmpeg" DOWNLOAD_DIR "${_ffmpeg_cache}"
    URL "${_ffmpeg_url}" URL_HASH "SHA256=${_ffmpeg_hash}" DOWNLOAD_NAME "${_ffmpeg_archive}"
    CONFIGURE_COMMAND ${_encoder_env} <SOURCE_DIR>/configure
        "--prefix=${_encoder_prefix}" "--arch=${GUACENC_PROCESSOR}" "--target-os=${_encoder_os}"
        --enable-cross-compile "--cc=${GUACENC_CC}" "--cxx=${GUACENC_CXX}"
        "--ar=${GUACENC_AR}" "--ranlib=${GUACENC_RANLIB}" --disable-stripping
        --pkg-config-flags=--static ${_link_flags} ${_encoder_nm}
        --disable-everything --disable-autodetect --disable-network --disable-doc --disable-debug
        --disable-avdevice --disable-postproc --disable-programs --enable-ffmpeg
        --enable-gpl --enable-libx264 --enable-encoder=libx264 --enable-decoder=rawvideo
        --enable-demuxer=rawvideo,matroska --enable-muxer=mp4 --enable-protocol=file,pipe
        --enable-filter=scale,format,buffer,buffersink,fps
    BUILD_COMMAND ${_make} "-j${GUACENC_JOBS}" "ffmpeg${GUACENC_EXE_SUFFIX}"
    INSTALL_COMMAND "${CMAKE_COMMAND}" -E make_directory "${_encoder_prefix}/bin"
        COMMAND "${CMAKE_COMMAND}" -E copy_if_different <BINARY_DIR>/ffmpeg${GUACENC_EXE_SUFFIX} "${GUACENC_DESKTOP_FFMPEG}"
    BUILD_BYPRODUCTS "${GUACENC_DESKTOP_FFMPEG}")

if(PROJECT_NAME STREQUAL "guacenc_encoder")
    add_dependencies(desktop-ffmpeg encoder-ffmpeg)
    return()
endif()

# Ship the exact unmodified source archives, upstream notices and recipe
# alongside the encoder, including when the application is distributed offline.
ExternalProject_Get_Property(encoder-ffmpeg SOURCE_DIR)
set(_ffmpeg_src "${SOURCE_DIR}")
ExternalProject_Get_Property(encoder-x264 SOURCE_DIR)
set(_x264_src "${SOURCE_DIR}")
set(_notices "${GUACENC_DESKTOP_FFMPEG_NOTICES}")
add_custom_target(encoder-sources
    COMMAND "${CMAKE_COMMAND}" -E make_directory "${_notices}/source/cmake"
    COMMAND "${CMAKE_COMMAND}" -E copy_if_different "${_ffmpeg_src}/COPYING.GPLv2" "${_ffmpeg_src}/LICENSE.md" "${_notices}/"
    COMMAND "${CMAKE_COMMAND}" -E copy_if_different "${_x264_src}/COPYING" "${_notices}/COPYING.x264"
    COMMAND "${CMAKE_COMMAND}" -E copy_if_different "${_ffmpeg_cache}/${_ffmpeg_archive}"
        "${_x264_cache}/${_x264_archive}" "${_encoder_source}/encoder-source/CMakeLists.txt"
        "${CMAKE_CURRENT_SOURCE_DIR}/docs/encoder/README.md" "${_notices}/source/"
    COMMAND "${CMAKE_COMMAND}" -E copy_if_different "${_encoder_source}/FFmpeg.cmake" "${_encoder_source}/zig.cmake"
        "${_encoder_source}/MacOSSDK.cmake" "${_encoder_source}/macos-sdk.lock.json" "${_encoder_source}/PatchFFmpegDarwin.cmake"
        "${_encoder_source}/PatchFFmpegWindows.cmake" "${_notices}/source/cmake/"
    DEPENDS encoder-ffmpeg VERBATIM)
add_dependencies(desktop-ffmpeg encoder-sources)
