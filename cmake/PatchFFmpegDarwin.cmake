# FFmpeg explicitly passes ld64's default -dynamic mode. Zig 0.17's Mach-O
# linker already emits dynamic executables and rejects this redundant option.
file(READ "${SOURCE_DIR}/configure" script)
set(original "add_ldflags -Wl,-dynamic,-search_paths_first")
set(patched "add_ldflags -Wl,-search_paths_first")
if(script MATCHES "${original}")
    string(REPLACE "${original}" "${patched}" script "${script}")
    file(WRITE "${SOURCE_DIR}/configure" "${script}")
elseif(NOT script MATCHES "${patched}")
    message(FATAL_ERROR "FFmpeg Darwin linker flags changed; review the pinned configure script")
endif()
