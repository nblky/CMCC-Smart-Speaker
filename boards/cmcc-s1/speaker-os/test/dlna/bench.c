// SPDX-License-Identifier: GPL-2.0-only
// Single controller thread. Exercise the patched playbin and its bus handlers
// with an in-memory sink. No device, multicast discovery, or hardware mixer.
#include "output_gstreamer.c"

void register_mime_type(const char *s) {}
void upnp_transport_begin_output(void) {}
int upnp_transport_try_begin_output(void) { return 1; }
void upnp_transport_end_output(void) {}

static gint64 start_us;
static gint first_ms, last_ms, max_gap_ms;

static void handoff(GstElement *sink, GstBuffer *buffer, GstPad *pad, gpointer data)
{
    gint ms = (g_get_monotonic_time() - start_us) / 1000;
    if (last_ms)
        max_gap_ms = MAX(max_gap_ms, ms - last_ms);
    last_ms = ms;
    g_atomic_int_compare_and_exchange(&first_ms, 0, ms);
}

static void inspect_queue(GstElement *playbin, GstElement *element, gpointer unused)
{
    GstElementFactory *factory = gst_element_get_factory(element);
    if (!factory || g_strcmp0(gst_plugin_feature_get_name(GST_PLUGIN_FEATURE(factory)), "queue2"))
        return;
    double high;
    guint64 duration;
    g_object_get(element, "high-watermark", &high, "max-size-time", &duration, NULL);
    g_print("queue_ms=%" G_GUINT64_FORMAT " high=%d\n", duration / GST_MSECOND, (int)round(high * 100));
}

static void pump(gint ms, gboolean until_first)
{
    while (g_get_monotonic_time() - start_us < ms * 1000) {
        if (until_first && g_atomic_int_get(&first_ms)) break;
        g_main_context_iteration(NULL, FALSE);
        g_usleep(1000);
    }
}

int main(int argc, char **argv)
{
    if (argc != 4) return 1;
    gst_init(&argc, &argv);
    buffer_duration = g_ascii_strtod(argv[1], NULL);
    static char pipeline[] = "audioconvert ! audioresample ! audio/x-raw,format=S16LE,"
        "channels=2,rate=48000 ! fakesink name=bench sync=true signal-handoffs=true";
    audio_pipe = pipeline;
    if (output_gstreamer_init()) return 2;
    g_signal_connect(player_, "element-setup", G_CALLBACK(inspect_queue), NULL);
    GstElement *sink;
    g_object_get(player_, "audio-sink", &sink, NULL);
    GstElement *probe = gst_bin_get_by_name(GST_BIN(sink), "bench");
    g_signal_connect(probe, "handoff", G_CALLBACK(handoff), NULL);
    output_gstreamer_set_uri(argv[2], NULL);
    start_us = g_get_monotonic_time();
    if (output_gstreamer_play(NULL)) return 3;
    if (!strcmp(argv[3], "pause")) {
        pump(170, FALSE);
        if (output_gstreamer_pause()) return 4;
        pump(2600, FALSE);
        if (g_atomic_int_get(&first_ms) || buffering) return 5;
        if (output_gstreamer_play(NULL)) return 6;
    }
    pump(9000, TRUE);
    if (!strcmp(argv[3], "jitter")) pump(10800, FALSE);
    if (output_gstreamer_stop() || !g_atomic_int_get(&first_ms)) return 7;
    g_print("first_ms=%d last_ms=%d max_gap_ms=%d\n", first_ms, last_ms, max_gap_ms);
    gst_object_unref(probe);
    gst_object_unref(sink);
    return 0;
}
