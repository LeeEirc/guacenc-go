#include "jpeg.h"

#include <setjmp.h>
#include <stdio.h>
#include <jpeglib.h>

struct jpeg_errors {
    struct jpeg_error_mgr base;
    jmp_buf failed;
};

static void jpeg_failed(j_common_ptr jpeg) {
    struct jpeg_errors* errors = (struct jpeg_errors*) jpeg->err;
    longjmp(errors->failed, 1);
}

/* The caller owns both objects across longjmp, including when a scanline
 * fails after the surface has been allocated. */
static int decode(struct jpeg_decompress_struct* jpeg, unsigned char* data,
        int length, cairo_surface_t** surface) {
    struct jpeg_errors* errors = (struct jpeg_errors*) jpeg->err;
    if (setjmp(errors->failed))
        return 0;
    jpeg_create_decompress(jpeg);
    jpeg_mem_src(jpeg, data, length);
    if (jpeg_read_header(jpeg, TRUE) != JPEG_HEADER_OK)
        return 0;

    /* libjpeg-turbo can write Cairo's native-endian RGB24 words directly. */
#if __BYTE_ORDER__ == __ORDER_BIG_ENDIAN__
    jpeg->out_color_space = JCS_EXT_ARGB;
#else
    jpeg->out_color_space = JCS_EXT_BGRA;
#endif
    jpeg_start_decompress(jpeg);
    *surface = cairo_image_surface_create(CAIRO_FORMAT_RGB24,
            jpeg->output_width, jpeg->output_height);
    if (cairo_surface_status(*surface) != CAIRO_STATUS_SUCCESS)
        return 0;
    unsigned char* pixels = cairo_image_surface_get_data(*surface);
    size_t stride = cairo_image_surface_get_stride(*surface);
    while (jpeg->output_scanline < jpeg->output_height) {
        JSAMPROW row = pixels + jpeg->output_scanline * stride;
        if (jpeg_read_scanlines(jpeg, &row, 1) != 1)
            return 0;
    }
    cairo_surface_mark_dirty(*surface);
    /* A missing scan or end marker may only raise a libjpeg warning. */
    return jpeg_finish_decompress(jpeg) && !jpeg->err->num_warnings;
}

cairo_surface_t* guacenc_jpeg_decoder(unsigned char* data, int length) {
    if (length <= 0)
        return NULL;
    struct jpeg_decompress_struct jpeg = {0};
    struct jpeg_errors errors;
    jpeg.err = jpeg_std_error(&errors.base);
    errors.base.error_exit = jpeg_failed;
    cairo_surface_t* surface = NULL;
    int ok = decode(&jpeg, data, length, &surface);
    jpeg_destroy_decompress(&jpeg);
    if (!ok) {
        cairo_surface_destroy(surface);
        return NULL;
    }
    return surface;
}
