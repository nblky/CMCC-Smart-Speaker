// SPDX-License-Identifier: GPL-2.0-only
// Mirror the panel's media level only while an AirPlay session is active.
#define _GNU_SOURCE
#include <gio/gio.h>
#include <errno.h>
#include <math.h>
#include <poll.h>
#include <stddef.h>
#include <stdio.h>
#include <string.h>
#include <sys/file.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>
#include <fcntl.h>
#include "../voice/sl1-volume.h"

#define SERVICE "org.gnome.ShairportSync"
#define OBJECT "/org/gnome/ShairportSync"
enum { UNKNOWN = -1 };

static GDBusProxy *receiver, *remote;
static int last_panel = UNKNOWN, last_phone = UNKNOWN;
static gint64 ack_deadline, retry_after;
static char *session_owner;

/* A fresh abstract return address also discards late replies after a timeout. */
static int panel(const char *command) {
    struct sockaddr_un reply = {.sun_family = AF_UNIX};
    struct sockaddr_un addr = {.sun_family = AF_UNIX, .sun_path = "/run/sl1-panel.sock"};
    int fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC | SOCK_NONBLOCK, 0);
    if (fd < 0) return UNKNOWN;
    char text[384];
    int result = UNKNOWN;
    if (bind(fd, (void *)&reply, offsetof(struct sockaddr_un, sun_path)) == 0 &&
        connect(fd, (void *)&addr, sizeof(addr)) == 0 &&
        send(fd, command, strlen(command), 0) >= 0) {
        struct pollfd input = {fd, POLLIN, 0};
        if (poll(&input, 1, 80) > 0) {
            ssize_t n = recv(fd, text, sizeof(text)-1, 0);
            if (n > 0) {
                text[n] = 0;
                int level, percent;
                if (sscanf(text, "{\"level\":%d,\"percent\":%d,", &level, &percent) == 2 &&
                    level >= 0 && level < VOLUME_LEVELS)
                    result = strstr(text, "\"mediaMuted\":true") ? 0 : percent;
            }
        }
    }
    close(fd);
    return result;
}

static int phone_level(void) {
    g_autoptr(GVariant) active = g_dbus_proxy_get_cached_property(receiver, "Active");
    g_autoptr(GVariant) state = g_dbus_proxy_get_cached_property(remote, "PlayerState");
    g_autoptr(GVariant) value = g_dbus_proxy_get_cached_property(remote, "AirplayVolume");
    if (!active || !g_variant_get_boolean(active) || !state || !value) return UNKNOWN;
    const char *player = g_variant_get_string(state, NULL);
    if (strcmp(player, "Playing") && strcmp(player, "Paused")) return UNKNOWN;
    double db = g_variant_get_double(value);
    if (!isfinite(db) || db > 0) return UNKNOWN;
    return sl1_airplay_percent(db);
}

static gboolean sync_keys(gpointer unused) {
    (void)unused;
    g_autofree char *owner = g_dbus_proxy_get_name_owner(remote);
    int phone = phone_level();
    if (g_strcmp0(owner, session_owner)) {
        g_free(session_owner);
        session_owner = g_strdup(owner);
        last_phone = UNKNOWN;
        ack_deadline = retry_after = 0;
    }
    if (phone == UNKNOWN || !owner) {
        last_phone = UNKNOWN;
        ack_deadline = retry_after = 0;
        return G_SOURCE_CONTINUE;
    }
    int local = panel("state");
    if (local == UNKNOWN) return G_SOURCE_CONTINUE;
    // Ignore intermediate sender echoes after a press, while accepting further presses.
    if (ack_deadline && phone == last_panel) {
        ack_deadline = 0;
        last_phone = phone;
    } else if (ack_deadline && g_get_monotonic_time() >= ack_deadline) {
        ack_deadline = 0;
    }
    // On a new session the sender supplies the initial volume.
    if (!ack_deadline && phone != last_phone) {
        if (local != phone) {
            char cmd[32];
            snprintf(cmd, sizeof(cmd), "volume-percent %d", phone);
            if (panel(cmd) != phone) return G_SOURCE_CONTINUE;
        }
        last_phone = last_panel = phone;
    } else if (local != last_panel && g_get_monotonic_time() >= retry_after) {
        double db = sl1_airplay_volume(local);
        g_autoptr(GError) error = NULL;
        g_autoptr(GVariant) result = g_dbus_connection_call_sync(
            g_dbus_proxy_get_connection(remote), owner, OBJECT, SERVICE ".RemoteControl",
            "SetAirplayVolume", g_variant_new("(d)", db), NULL, G_DBUS_CALL_FLAGS_NO_AUTO_START,
            3200, NULL, &error);
        if (result) {
            retry_after = 0;
            last_panel = local;
            ack_deadline = g_get_monotonic_time() + 500000;
        } else {
            g_printerr("AirPlay volume update: %s\n", error->message);
            retry_after = g_get_monotonic_time() + 2 * G_TIME_SPAN_SECOND;
            ack_deadline = 0;
        }
    }
    return G_SOURCE_CONTINUE;
}

/* D-Bus wakes the bridge when playback starts or its owner changes. Only
 * an active session needs the 100 ms panel poll for physical button presses. */
static guint panel_timer;

static void update_timer(void)
{
    if (phone_level() != UNKNOWN) {
        if (!panel_timer)
            panel_timer = g_timeout_add(100, sync_keys, NULL);
    } else {
        if (panel_timer) {
            g_source_remove(panel_timer);
            panel_timer = 0;
        }
        last_phone = UNKNOWN;
        ack_deadline = retry_after = 0;
    }
}

static void properties_changed(GDBusProxy *proxy, GVariant *values,
                               const gchar *const *invalidated, gpointer data)
{
    update_timer();
}

static void owner_changed(GObject *object, GParamSpec *property, gpointer data)
{
    update_timer();
}

int main(void) {
    int lock = open("/run/sl1-airplay/keys.lock", O_CREAT | O_RDWR | O_CLOEXEC, 0600);
    if (lock < 0) return 1;
    if (flock(lock, LOCK_EX | LOCK_NB)) return errno == EWOULDBLOCK ? 0 : 1;
    receiver = g_dbus_proxy_new_for_bus_sync(G_BUS_TYPE_SYSTEM, G_DBUS_PROXY_FLAGS_DO_NOT_AUTO_START,
        NULL, SERVICE, OBJECT, SERVICE, NULL, NULL);
    remote = g_dbus_proxy_new_for_bus_sync(G_BUS_TYPE_SYSTEM, G_DBUS_PROXY_FLAGS_DO_NOT_AUTO_START,
        NULL, SERVICE, OBJECT, SERVICE ".RemoteControl", NULL, NULL);
    if (!receiver || !remote) return 1;
    g_signal_connect(receiver, "g-properties-changed", G_CALLBACK(properties_changed), NULL);
    g_signal_connect(remote, "g-properties-changed", G_CALLBACK(properties_changed), NULL);
    g_signal_connect(remote, "notify::g-name-owner", G_CALLBACK(owner_changed), NULL);
    update_timer();
    g_main_loop_run(g_main_loop_new(NULL, FALSE));
    return 0;
}
