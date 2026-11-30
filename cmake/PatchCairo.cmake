# Cairo 1.18.4 enables its desktop Win32 backends unconditionally. Add a feature
# option in the extracted build copy so the same image-only recipe is used on
# every target. Fail loudly if a future upstream update changes this context.
file(READ "${SOURCE_DIR}/meson.build" _build)
set(_old "if host_machine.system() == 'windows'\n  add_languages('cpp', native: false)")
set(_new "if host_machine.system() == 'windows' and not get_option('win32').disabled()\n  add_languages('cpp', native: false)")
string(FIND "${_build}" "${_new}" _patched)
if(_patched EQUAL -1)
    string(FIND "${_build}" "${_old}" _position)
    if(_position EQUAL -1)
        message(FATAL_ERROR "Cairo Win32 backend patch no longer matches the pinned source")
    endif()
    string(REPLACE "${_old}" "${_new}" _build "${_build}")
    file(WRITE "${SOURCE_DIR}/meson.build" "${_build}")
endif()
file(READ "${SOURCE_DIR}/meson.options" _options)
if(NOT _options MATCHES "option\\('win32'")
    file(APPEND "${SOURCE_DIR}/meson.options"
        "\noption('win32', type : 'feature', value : 'auto', description : 'Win32 desktop surface and font backends')\n")
endif()
