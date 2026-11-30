# FFmpeg's MinGW binutils workaround for PE relocations uses an ld option
# that Zig's COFF linker rejects. Probe that option before enabling it.
file(READ "${SOURCE_DIR}/configure" script)
set(flag "-Wl,--pic-executable,-e,mainCRTStartup")
set(original "disabled debug && add_ldexeflags ${flag}")
set(patched "disabled debug && test_ldflags ${flag} && add_ldexeflags ${flag}")
if(script MATCHES "${original}")
    string(REPLACE "${original}" "${patched}" script "${script}")
    file(WRITE "${SOURCE_DIR}/configure" "${script}")
elseif(NOT script MATCHES "${patched}")
    message(FATAL_ERROR "FFmpeg MinGW linker flags changed. Review the pinned configure script.")
endif()
