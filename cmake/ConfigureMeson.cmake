set(_arguments setup "${BINARY_DIR}" "${SOURCE_DIR}"
    "--prefix=${PREFIX}" --libdir=lib --buildtype=release --wrap-mode=nofallback
    "--cross-file=${CROSS_FILE}" -Ddefault_library=static -Dprefer_static=true
    -Db_staticpic=true)
if(EXISTS "${BINARY_DIR}/meson-private/coredata.dat")
    list(APPEND _arguments --reconfigure)
endif()
if(DEPENDENCY STREQUAL "pixman")
    list(APPEND _arguments -Dtests=disabled -Ddemos=disabled -Dgtk=disabled
        -Dlibpng=disabled -Dopenmp=disabled)
elseif(DEPENDENCY STREQUAL "cairo")
    list(APPEND _arguments -Dauto_features=disabled -Dpng=enabled -Dwin32=disabled)
else()
    message(FATAL_ERROR "Unsupported Meson dependency ${DEPENDENCY}")
endif()
execute_process(COMMAND "${MESON}" ${_arguments} COMMAND_ERROR_IS_FATAL ANY)
