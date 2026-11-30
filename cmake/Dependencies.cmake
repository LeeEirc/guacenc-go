# Native dependencies are built for the target by Zig. ExternalProject keeps
# each upstream build system intact while CMake owns the dependency graph.
include(ExternalProject)
find_program(GUACENC_MESON meson REQUIRED)
find_program(GUACENC_PKG_CONFIG NAMES pkg-config pkgconf REQUIRED)

set(GUACENC_DOWNLOAD_CACHE "${CMAKE_SOURCE_DIR}/build/downloads" CACHE PATH
    "Shared cache of checksum-verified upstream archives")
file(MAKE_DIRECTORY "${GUACENC_DEPS_PREFIX}/include" "${GUACENC_DEPS_PREFIX}/lib")
file(READ "${CMAKE_SOURCE_DIR}/libguacenc/deps.lock.json" _guacenc_lock)
string(JSON _guacenc_dependency_count LENGTH "${_guacenc_lock}" dependencies)
math(EXPR _guacenc_dependency_last "${_guacenc_dependency_count} - 1")
set(_guacenc_dependency_targets)
set(_guacenc_common_cmake_args
    "-DCMAKE_TOOLCHAIN_FILE:FILEPATH=${CMAKE_TOOLCHAIN_FILE}"
    "-DGUACENC_TARGET:STRING=${GUACENC_TARGET}"
    "-DGUACENC_ZIG:FILEPATH=${GUACENC_ZIG}"
    "-DGUACENC_DEPS_PREFIX:PATH=${GUACENC_DEPS_PREFIX}"
    "-DGUACENC_MACOS_SDK:PATH=${GUACENC_MACOS_SDK}"
    "-DCMAKE_BUILD_TYPE:STRING=Release"
    "-DCMAKE_INSTALL_PREFIX:PATH=${GUACENC_DEPS_PREFIX}"
    "-DCMAKE_INSTALL_LIBDIR:STRING=lib"
    "-DCMAKE_POSITION_INDEPENDENT_CODE:BOOL=ON"
    # On macOS an SDK also contains zlib.h. Treat target dependency headers as
    # normal includes so libpng uses the pinned zlib during every build step.
    "-DCMAKE_NO_SYSTEM_FROM_IMPORTED:BOOL=ON"
    "-DBUILD_SHARED_LIBS:BOOL=OFF")
set(_guacenc_meson_environment
    "PKG_CONFIG_PATH="
    "PKG_CONFIG_LIBDIR=${GUACENC_DEPS_PREFIX}/lib/pkgconfig"
    "PKG_CONFIG_SYSROOT_DIR=")

foreach(_i RANGE 0 ${_guacenc_dependency_last})
    foreach(_field name version url sha256 archive)
        string(JSON _${_field} GET "${_guacenc_lock}" dependencies ${_i} ${_field})
    endforeach()
    set(_target "guacenc_dep_${_name}")
    set(_source "${CMAKE_BINARY_DIR}/deps/src/${_name}")
    set(_binary "${CMAKE_BINARY_DIR}/deps/build/${_name}")
    # ExternalProject verifies the cached download before accessing the URL.
    # Keep the URL stable across reconfiguration so a second make dev reuses
    # the existing source tree, objects and installed libraries.
    set(_common
        PREFIX "${CMAKE_BINARY_DIR}/deps/stamps/${_name}"
        SOURCE_DIR "${_source}"
        BINARY_DIR "${_binary}"
        DOWNLOAD_DIR "${GUACENC_DOWNLOAD_CACHE}"
        DOWNLOAD_NAME "${_archive}"
        URL "${_url}"
        URL_HASH "SHA256=${_sha256}"
        DOWNLOAD_EXTRACT_TIMESTAMP FALSE
        UPDATE_COMMAND "")
    set(_args ${_guacenc_common_cmake_args})
    set(_depends)
    set(_library "${_name}")
    if(_name STREQUAL "zlib")
        set(_library z)
        ExternalProject_Add(${_target} ${_common}
            CMAKE_GENERATOR Ninja
            CMAKE_ARGS ${_args} -DZLIB_BUILD_EXAMPLES:BOOL=OFF
            BUILD_COMMAND "${CMAKE_COMMAND}" --build <BINARY_DIR>
                --target zlibstatic --parallel "${GUACENC_JOBS}"
            INSTALL_COMMAND "${CMAKE_COMMAND}"
                "-DSOURCE_DIR=${_source}" "-DBINARY_DIR=${_binary}"
                "-DPREFIX=${GUACENC_DEPS_PREFIX}" "-DVERSION=${_version}"
                -P "${CMAKE_CURRENT_LIST_DIR}/InstallZlib.cmake"
            BUILD_BYPRODUCTS "${GUACENC_DEPS_PREFIX}/lib/libz.a")
        ExternalProject_Add_StepDependencies(${_target} install
            "${CMAKE_CURRENT_LIST_DIR}/InstallZlib.cmake")
    elseif(_name STREQUAL "pixman" OR _name STREQUAL "cairo")
        set(_patch)
        if(_name STREQUAL "pixman")
            set(_library pixman-1)
        else()
            set(_depends guacenc_dep_zlib guacenc_dep_png guacenc_dep_pixman)
            set(_patch PATCH_COMMAND "${CMAKE_COMMAND}" "-DSOURCE_DIR=${_source}"
                -P "${CMAKE_CURRENT_LIST_DIR}/PatchCairo.cmake")
        endif()
        ExternalProject_Add(${_target} ${_common} ${_patch}
            DEPENDS ${_depends}
            CONFIGURE_COMMAND "${CMAKE_COMMAND}" -E env ${_guacenc_meson_environment}
                "${CMAKE_COMMAND}" "-DMESON=${GUACENC_MESON}"
                "-DDEPENDENCY=${_name}" "-DSOURCE_DIR=${_source}"
                "-DBINARY_DIR=${_binary}" "-DPREFIX=${GUACENC_DEPS_PREFIX}"
                "-DCROSS_FILE=${GUACENC_MESON_CROSS_FILE}"
                -P "${CMAKE_CURRENT_LIST_DIR}/ConfigureMeson.cmake"
            BUILD_COMMAND "${CMAKE_COMMAND}" -E env ${_guacenc_meson_environment}
                "${GUACENC_MESON}" compile -C <BINARY_DIR> --jobs "${GUACENC_JOBS}"
            INSTALL_COMMAND "${CMAKE_COMMAND}" -E env ${_guacenc_meson_environment}
                "${GUACENC_MESON}" install -C <BINARY_DIR> --no-rebuild
            BUILD_BYPRODUCTS "${GUACENC_DEPS_PREFIX}/lib/lib${_library}.a")
        ExternalProject_Add_StepDependencies(${_target} configure
            "${CMAKE_CURRENT_LIST_DIR}/ConfigureMeson.cmake"
            "${GUACENC_MESON_CROSS_FILE}")
        if(_name STREQUAL "cairo")
            ExternalProject_Add_StepDependencies(${_target} patch
                "${CMAKE_CURRENT_LIST_DIR}/PatchCairo.cmake")
        endif()
    else()
        if(_name STREQUAL "png")
            set(_depends guacenc_dep_zlib)
            list(APPEND _args -DPNG_SHARED:BOOL=OFF -DPNG_STATIC:BOOL=ON
                -DPNG_TESTS:BOOL=OFF -DPNG_TOOLS:BOOL=OFF -DPNG_FRAMEWORK:BOOL=OFF
                "-DZLIB_LIBRARY:FILEPATH=${GUACENC_DEPS_PREFIX}/lib/libz.a"
                "-DZLIB_INCLUDE_DIR:PATH=${GUACENC_DEPS_PREFIX}/include")
        elseif(_name STREQUAL "jpeg")
            if(GUACENC_TARGET STREQUAL "darwin-amd64")
                # CMake's Darwin NASM backend requires this tool during
                # compiler detection, even when only static archives are built.
                find_program(GUACENC_LLVM_CONFIG NAMES llvm-config)
                if(GUACENC_LLVM_CONFIG)
                    execute_process(COMMAND "${GUACENC_LLVM_CONFIG}" --bindir OUTPUT_VARIABLE _llvm_bin OUTPUT_STRIP_TRAILING_WHITESPACE)
                endif()
                find_program(GUACENC_INSTALL_NAME_TOOL NAMES llvm-install-name-tool install_name_tool HINTS "${_llvm_bin}" REQUIRED)
                list(APPEND _args "-DCMAKE_INSTALL_NAME_TOOL:FILEPATH=${GUACENC_INSTALL_NAME_TOOL}")
            endif()
            list(APPEND _args -DENABLE_SHARED:BOOL=OFF -DENABLE_STATIC:BOOL=ON
                -DWITH_TURBOJPEG:BOOL=OFF -DWITH_SIMD:BOOL=ON -DREQUIRE_SIMD:BOOL=OFF)
        elseif(_name STREQUAL "webp")
            foreach(_feature ANIM_UTILS CWEBP DWEBP GIF2WEBP IMG2WEBP VWEBP WEBPINFO
                    WEBPMUX EXTRAS LIBWEBPMUX LIBWEBPDEMUX TESTS)
                list(APPEND _args "-DWEBP_BUILD_${_feature}:BOOL=OFF")
            endforeach()
        else()
            message(FATAL_ERROR "No native dependency recipe for ${_name}")
        endif()
        ExternalProject_Add(${_target} ${_common}
            DEPENDS ${_depends}
            CMAKE_GENERATOR Ninja CMAKE_ARGS ${_args}
            BUILD_COMMAND "${CMAKE_COMMAND}" --build <BINARY_DIR>
                --parallel "${GUACENC_JOBS}"
            INSTALL_COMMAND "${CMAKE_COMMAND}" --install <BINARY_DIR>
            BUILD_BYPRODUCTS "${GUACENC_DEPS_PREFIX}/lib/lib${_library}.a")
    endif()
    ExternalProject_Add_Step(${_target} license
        COMMAND "${CMAKE_COMMAND}" "-DDEPENDENCY=${_name}"
            "-DSOURCE_DIR=${_source}" "-DPREFIX=${GUACENC_DEPS_PREFIX}"
            -P "${CMAKE_CURRENT_LIST_DIR}/InstallDependencyLicense.cmake"
        DEPENDEES install DEPENDS "${CMAKE_CURRENT_LIST_DIR}/InstallDependencyLicense.cmake")
    list(APPEND _guacenc_dependency_targets ${_target})
endforeach()

add_custom_target(guacenc_deps DEPENDS ${_guacenc_dependency_targets})
