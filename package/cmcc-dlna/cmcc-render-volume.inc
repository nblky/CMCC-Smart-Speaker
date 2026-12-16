/* SPDX-License-Identifier: GPL-2.0-only */
/* Included by the renderer's RenderingControl implementation. */
#include <poll.h>
#include <stddef.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>
#include "cmcc-volume.h"

static int current_level = -1, current_mute = -1;
static double cmcc_db(int level) {
	return cmcc_media_db(level);
}

static void apply_panel_level(int level, int mute) {
	if (level != current_level || mute != current_mute) {
		double db = cmcc_db(level);
		char value[12], scaled_db[12];
		snprintf(value, sizeof(value), "%d", mute ? 0 : level);
		snprintf(scaled_db, sizeof(scaled_db), "%d", (int)lround(db * 256));
		change_volume(value, scaled_db);
		/* PCM gain is applied once by media_speaker. */
		current_level = level;
	}
	if (mute != current_mute) {
		set_mute_toggle(mute);
		current_mute = mute;
	}
}

/* Boards with a direct ALSA PCM apply volume in GStreamer. */
static int software_volume_command(const char *cmd) {
    static int level = 50;
    static int muted;
    static int applied_level = -1;
    static int applied_mute = -1;
    int value;
    if (sscanf(cmd, "volume-scale %d 100", &value) == 1) {
        level = CLAMP(value, 0, 100);
        muted = level == 0;
    } else if (sscanf(cmd, "media-mute %d", &value) == 1) {
        muted = value != 0;
    } else if (strcmp(cmd, "state") != 0) {
        return -1;
    }
    if (level == applied_level && muted == applied_mute)
        return 0;

    double db = level <= 50 ? -60.0 + 0.8 * level : -40.0 + 0.4 * level;
    char volume[12], scaled_db[12];
    snprintf(volume, sizeof(volume), "%d", level);
    snprintf(scaled_db, sizeof(scaled_db), "%d", (int)lround(db * 256));
    change_volume(volume, scaled_db);
    output_set_volume(pow(10.0, db / 20.0));
    set_mute_toggle(muted);
    applied_level = level;
    applied_mute = muted;
    return 0;
}

static int panel_volume_command(const char *cmd) {
	if (getenv("CMCC_DLNA_NATIVE_VOLUME"))
		return software_volume_command(cmd);

	struct sockaddr_un local = {.sun_family = AF_UNIX};
	struct sockaddr_un remote = {.sun_family = AF_UNIX, .sun_path = "/run/cmcc-media-volume.sock"};
	int fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC | SOCK_NONBLOCK, 0);
	if (fd < 0) return -1;
	int rc = -1;
	struct pollfd pfd = {fd, POLLIN, 0};
	char reply[320];
	if (bind(fd, (struct sockaddr *)&local, offsetof(struct sockaddr_un, sun_path)) == 0 &&
	    connect(fd, (struct sockaddr *)&remote, sizeof(remote)) == 0 &&
	    send(fd, cmd, strlen(cmd), 0) >= 0 && poll(&pfd, 1, 100) > 0) {
		ssize_t n = recv(fd, reply, sizeof(reply)-1, 0);
		if (n > 0) {
			reply[n] = 0;
			int level;
			if (sscanf(reply, "{\"level\":%d,", &level) == 1 && level >= 0 && level < VOLUME_LEVELS) {
				apply_panel_level(level, strstr(reply, "\"mediaMuted\":true") != NULL);
				rc = 0;
			}
		}
	}
	close(fd);
	return rc;
}

void cmcc_sync_volume(void) {
	service_lock();
	panel_volume_command("state");
	service_unlock();
}

static gboolean refresh_panel_volume(gpointer unused) {
	(void)unused;
	if (getenv("CMCC_DLNA_NATIVE_VOLUME"))
		return G_SOURCE_REMOVE;
	cmcc_sync_volume();
	return G_SOURCE_CONTINUE;
}

static int panel_set_level(struct action_event *event, int level) {
	char cmd[32];
	if (getenv("CMCC_DLNA_NATIVE_VOLUME"))
		level = (int)lround(100.0 * level / (VOLUME_LEVELS - 1));
	snprintf(cmd, sizeof(cmd), "volume-scale %d 100", level);
	if (panel_volume_command(cmd) == 0) return 0;
	upnp_set_error(event, 501, "Panel unavailable");
	return -1;
}
