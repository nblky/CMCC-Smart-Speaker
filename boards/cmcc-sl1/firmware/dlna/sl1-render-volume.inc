/* SPDX-License-Identifier: GPL-2.0-only */
/* Included by the renderer's RenderingControl implementation. */
#include <poll.h>
#include <stddef.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>
#include "sl1-volume.h"

static int current_level = -1, current_mute = -1;
static double sl1_db(int level) {
	return sl1_media_db(level);
}

static void apply_panel_level(int level, int mute) {
	if (level != current_level || mute != current_mute) {
		double db = sl1_db(level);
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

static int panel_volume_command(const char *cmd) {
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

void sl1_sync_volume(void) {
	service_lock();
	panel_volume_command("state");
	service_unlock();
}

static gboolean refresh_panel_volume(gpointer unused) {
	(void)unused;
	sl1_sync_volume();
	return G_SOURCE_CONTINUE;
}

static int panel_set_level(struct action_event *event, int level) {
	char cmd[32];
	snprintf(cmd, sizeof(cmd), "volume-scale %d 100", level);
	if (panel_volume_command(cmd) == 0) return 0;
	upnp_set_error(event, 501, "Panel unavailable");
	return -1;
}
