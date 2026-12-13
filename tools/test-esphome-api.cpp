// Exercise the patched server over an isolated socket, without starting audio or HA.
#include <arpa/inet.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>

#include <atomic>
#include <cassert>
#include <cerrno>
#include <cstdio>
#include <fstream>
#include <string>
#include <thread>
#include <vector>

#include "app/CmccDeviceInfo.h"
#include "app/CmccWifiStatus.h"
#include "entities/CmccWifiText.h"
#include "protocol/ApiServer.h"
#include "protocol/Connection.h"
#include "state/ServerState.h"
#include "satellite/QuietSpeech.h"
#include "api.pb.h"

using namespace lva::proto;

namespace {
// Loopback in a network-isolated container. Ping is a barrier for all earlier
// frames on the same connection, so no sleeps are needed to check routing.
struct Client {
    int fd = socket(AF_INET, SOCK_STREAM, 0);
    Client() {
        sockaddr_in addr{};
        addr.sin_family = AF_INET;
        addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        addr.sin_port = htons(16053);
        timeval timeout{3, 0};
        assert(setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout)) == 0);
        assert(connect(fd, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) == 0);
        Send(1);
        Expect(2);
        Expect(36);
    }
    ~Client() { close(fd); }
    void Send(unsigned id, std::string_view body = {}) {
        const auto bytes = EncodeFrame(id, body);
        assert(write(fd, bytes.data(), bytes.size()) == static_cast<ssize_t>(bytes.size()));
    }
    void Expect(unsigned id) {
        std::vector<std::uint8_t> data;
        InboundFrame frame;
        std::size_t used = 0;
        while (ParseFrame(data, frame, used) == ParseStatus::kNeedMore) {
            std::uint8_t byte;
            assert(recv(fd, &byte, 1, 0) == 1);
            data.push_back(byte);
        }
        if (frame.msg_type_id != id)
            std::fprintf(stderr, "expected frame %u, received %u\n", id, frame.msg_type_id);
        assert(used == data.size() && frame.msg_type_id == id);
    }
    void Sync() { Send(7); Expect(8); }
    void Disconnect() { Send(5); Expect(6); }
};

void TestVoiceRouting() {
    lva::state::ServerState state{"/tmp/cmcc-test-policy.json"};
    std::atomic<int> resets{0}, requests{0};
    state.on_client_disconnected = [&] { ++resets; };
    state.handle_voice_message = [&](unsigned id, const auto&) {
        ++requests;
        if (id == 121) {
            state.broadcast(122, VoiceAssistantConfigurationResponse{});
            state.broadcast(106, VoiceAssistantAudio{});
            state.NotifyHa("test", "test", "test");
        }
        return true;
    };
    ApiServer server(state, {.bind_address = "127.0.0.1", .port = 16053});
    assert(server.Start() && server.SetListening(true));
    std::thread loop([&] { assert(server.Run() == 0); });
    Client owner, monitor;
    owner.Send(89, "\x08\x01");
    owner.Sync();
    monitor.Send(20);
    monitor.Send(89, "\x08\x01");
    monitor.Sync();
    owner.Send(121);
    owner.Expect(122);
    owner.Expect(106);
    monitor.Sync(); // No wake configuration, audio, or service calls on this connection.
    owner.Sync();   // Notifications wait until HA subscribes to services.
    owner.Send(34);
    owner.Expect(35);
    owner.Sync();
    for (auto id : {91, 92, 115, 119, 121, 123, 130}) monitor.Send(id);
    monitor.Send(89);
    monitor.Sync();
    assert(requests == 1 && resets == 0);
    owner.Send(89);
    owner.Send(89);
    owner.Sync();
    assert(resets == 1);
    monitor.Send(89, "\x08\x01");
    monitor.Send(91);
    monitor.Sync();
    assert(requests == 2);
    monitor.Disconnect();
    owner.Sync();
    assert(resets == 2);
    owner.Disconnect();
    server.Stop();
    loop.join();
    assert(resets == 2); // Closing a diagnostic connection must not stop playback.
}

struct Session {
    int peer;
    lva::state::ServerState state{"/tmp/cmcc-test-policy.json"};
    int setups = 0;
    Connection conn;

    int Open() {
        int fds[2];
        assert(socketpair(AF_UNIX, SOCK_STREAM, 0, fds) == 0);
        peer = fds[1];
        return fds[0];
    }
    Session() : conn(Open(), -1, state, "test") {
        state.esphome_version = kEspHomeVersion;
        state.version = lva::app::CmccFirmwareVersion("/tmp/release", "legacy");
        state.webserver_port = lva::app::CmccWebPort(nullptr);
        state.on_client_authenticated = [this] { ++setups; };
    }
    ~Session() { close(peer); }

    void ExpectQuiet() {
        char byte;
        assert(recv(peer, &byte, 1, MSG_DONTWAIT) == -1 && errno == EAGAIN);
    }

    bool Request(unsigned id, std::string_view body = {}) {
        const auto bytes = EncodeFrame(id, body);
        assert(write(peer, bytes.data(), bytes.size()) == static_cast<ssize_t>(bytes.size()));
        return conn.OnReadable();
    }

    template <typename T> T Reply(unsigned id) {
        std::vector<std::uint8_t> data;
        InboundFrame frame;
        std::size_t used = 0;
        while (ParseFrame(data, frame, used) == ParseStatus::kNeedMore) {
            std::uint8_t byte;
            assert(recv(peer, &byte, 1, MSG_DONTWAIT) == 1);
            data.push_back(byte);
        }
        assert(used == data.size() && frame.msg_type_id == id);
        T msg;
        assert(msg.ParseFromArray(frame.payload.data(), static_cast<int>(frame.payload.size())));
        return msg;
    }
};

void TestKeepalive() {
    using namespace std::chrono_literals;
    using Clock = std::chrono::steady_clock;
    Session pending;
    assert(pending.Request(7));
    pending.Reply<PingResponse>(8);
    pending.conn.PollMaintenance(Clock::now() + 61s);
    assert(pending.conn.closed());

    Session s;
    assert(s.Request(1));
    s.Reply<HelloResponse>(2);
    s.Reply<GetTimeRequest>(36);
    const auto now = Clock::now();
    s.conn.PollMaintenance(now + 59s);
    s.ExpectQuiet();
    s.conn.PollMaintenance(now + 61s);
    s.Reply<PingRequest>(7);
    s.Reply<GetTimeRequest>(36); // independent time sync retry
    s.conn.PollMaintenance(now + 149s);
    assert(!s.conn.closed());
    s.ExpectQuiet();
    assert(s.Request(8));
    s.conn.PollMaintenance(now + 151s);
    assert(!s.conn.closed());
    s.Reply<PingRequest>(7);
    s.conn.PollMaintenance(now + 152s);
    assert(s.conn.closed());
}

void TestBoardConfig() {
    using namespace lva::app;
    assert(CmccWebPort("") == 80 && CmccWebPort("0.0.0.0:80") == 80);
    assert(CmccWebPort("[::]:8080") == 8080);
    for (auto invalid : {"80", "host:", ":0", ":65536", ":-1", ":80x"}) {
        assert(CmccWebPort(invalid) == 0);
    }
    assert(CmccFirmwareVersion(nullptr, "") == "unknown");
    assert(CmccFirmwareVersion("/tmp/missing", "legacy") == "legacy");
    std::ofstream("/tmp/release") << "  \r\n";
    assert(CmccFirmwareVersion("/tmp/release", "") == "unknown");
    std::ofstream("/tmp/release") << "  test-fw\r\n";
}

void TestWifi() {
    using namespace lva::app;
    using namespace std::chrono_literals;
    assert(DecodeSsid(R"(A\\B\"C)") == "A\\B\"C");
    assert(DecodeSsid(R"(\xff)") == R"(\xff)");
    assert(DecodeSsid(R"(\x00)") == R"(\x00)");
    assert(DecodeSsid(R"(\xZ1)").empty());
    const std::string connected = "wpa_state=COMPLETED\nssid= A=B \n";
    for (auto ip : {"", "0.0.0.0", "127.0.0.1", "169.254.1.2", "::1", "invalid"}) {
        const auto data = WifiStatus::Parse(connected + "ip_address=" + ip);
        assert(data.ip.empty() && data.ssid == " A=B ");
    }
    assert(WifiStatus::Parse(connected + "mode=AP\nip_address=192.168.76.1").ip.empty());
    assert(WifiStatus::Parse("bssid=aa:bb:cc:dd:ee:ff\nwpa_state=COMPLETED").ssid.empty());

    // Exercise the actual nonblocking local socket with a deterministic clock.
    WifiStatusReader reader;
    const auto start = WifiStatusReader::Clock::now();
    assert(mkdir("/run/wpa_supplicant", 0700) == 0 || errno == EEXIST);
    const int fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_NONBLOCK, 0);
    const sockaddr_un peer{AF_UNIX, "/run/wpa_supplicant/wlan0"};
    assert(bind(fd, reinterpret_cast<const sockaddr*>(&peer), sizeof(peer)) == 0);
    auto reply = [&](std::string_view status) {
        char command[32];
        sockaddr_un client{};
        socklen_t len = sizeof(client);
        assert(recvfrom(fd, command, sizeof(command), 0, reinterpret_cast<sockaddr*>(&client), &len) == 6);
        assert(std::string_view(command, 6) == "STATUS");
        assert(sendto(fd, status.data(), status.size(), 0, reinterpret_cast<sockaddr*>(&client), len)
               == static_cast<ssize_t>(status.size()));
    };
    assert(!reader.Poll(start));
    assert(!reader.Poll(start + 50ms));
    reply("ssid=\\xe5\\xae\\xb6 5G\nip_address=192.0.2.5\nwpa_state=COMPLETED\n");
    auto wifi = reader.Poll(start + 100ms);
    assert(wifi && wifi->ssid == "\xe5\xae\xb6 5G" && wifi->ip == "192.0.2.5");
    for (auto offset = 150ms; offset < 60s; offset += 50ms) assert(!reader.Poll(start + offset));
    char byte;
    assert(recv(fd, &byte, 1, 0) == -1 && errno == EAGAIN);
    assert(!reader.Poll(start + 60s));
    reply(connected + "ip_address=192.0.2.5");
    wifi = reader.Poll(start + 60s + 50ms);
    assert(wifi && wifi->ssid == " A=B " && wifi->ip == "192.0.2.5");
    reader.Refresh();
    assert(!reader.Poll(start + 61s));
    reply("ssid=stale\nip_address=192.0.2.5\nwpa_state=DISCONNECTED\n");
    wifi = reader.Poll(start + 61s + 50ms);
    assert(wifi && wifi->ssid.empty() && wifi->ip.empty());
    assert(!reader.Poll(start + 121s));
    wifi = reader.Poll(start + 123s);
    assert(wifi && wifi->ssid.empty() && wifi->ip.empty());
    close(fd);
    assert(unlink(peer.sun_path) == 0);
}

void TestDiagnostic(Session& s) {
    using lva::entities::CmccWifiText;
    auto ip_sensor = std::make_unique<CmccWifiText>(42, "wifi_ip_address", "Wi-Fi IP Address", "mdi:ip-network");
    auto ssid_sensor = std::make_unique<CmccWifiText>(43, "wifi_ssid", "Wi-Fi SSID", "mdi:wifi");
    auto& ip = *ip_sensor;
    auto& ssid = *ssid_sensor;
    s.state.entities.push_back(std::move(ip_sensor));
    s.state.entities.push_back(std::move(ssid_sensor));
    assert(s.Request(11));
    auto entity = s.Reply<ListEntitiesTextSensorResponse>(18);
    assert(entity.key() == 42 && entity.object_id() == "wifi_ip_address");
    assert(entity.entity_category() == ENTITY_CATEGORY_DIAGNOSTIC && !entity.disabled_by_default());
    auto network = s.Reply<ListEntitiesTextSensorResponse>(18);
    assert(network.key() == 43 && network.object_id() == "wifi_ssid" && network.name() == "Wi-Fi SSID");
    assert(network.entity_category() == ENTITY_CATEGORY_DIAGNOSTIC && !network.disabled_by_default());
    s.Reply<ListEntitiesDoneResponse>(19);
    assert(s.Request(38) && !s.conn.states_subscribed());
    s.ExpectQuiet();
    assert(s.Request(20) && s.conn.states_subscribed());
    assert(s.Reply<TextSensorStateResponse>(27).missing_state());
    assert(s.Reply<TextSensorStateResponse>(27).missing_state());
    auto sink = s.conn.MakeSink();
    for (auto name : {"Wi-Fi A", "Wi-Fi B", ""}) {
        ssid.Update(name, sink);
        auto update = s.Reply<TextSensorStateResponse>(27);
        assert(update.key() == network.key() && update.state() == name);
        assert(update.missing_state() == update.state().empty());
        ssid.Update(name, sink);
        s.ExpectQuiet();
    }
    for (auto address : {"192.0.2.1", "192.0.2.2", ""}) {
        ip.Update(address, sink);
        auto update = s.Reply<TextSensorStateResponse>(27);
        assert(update.key() == entity.key() && update.state() == address);
        assert(update.missing_state() == update.state().empty());
        ip.Update(address, sink);
        s.ExpectQuiet();
    }
}

void Test(const char* model, const char* mac, bool legacy) {
    Session s;
    s.state.model = model;
    s.state.mac_address = mac;
    HelloRequest hello;
    hello.set_api_version_major(1);
    hello.set_api_version_minor(legacy ? 10 : 20);
    assert(s.Request(1, hello.SerializeAsString()));
    auto reply = s.Reply<HelloResponse>(2);
    assert(reply.api_version_major() == 1 && reply.api_version_minor() == 20);
    assert(reply.server_info() == kEspHomeVersion && s.conn.authenticated());
    s.Reply<GetTimeRequest>(36);
    if (legacy) {
        assert(s.Request(3));
        assert(!s.Reply<AuthenticationResponse>(4).invalid_password());
    }
    assert(s.setups == 1);
    assert(s.Request(9));
    auto info = s.Reply<DeviceInfoResponse>(10);
    assert(info.project_version() == "test-fw" && info.esphome_version() == reply.server_info());
    assert(info.manufacturer() == "CMCC" && info.model() == model && info.mac_address() == mac);
    assert(info.project_name() == std::string("CMCC.") + model && info.webserver_port() == 80);
    assert(info.voice_assistant_feature_flags() == 61);
    assert(s.Request(149));
    auto caps = s.Reply<DeviceCapabilitiesResponse>(150);
    assert(caps.voice_assistant().feature_flags() == info.voice_assistant_feature_flags());
    assert(caps.sendspin().client_id().empty());
    s.state.sendspin_client_id = std::string(43, 'A');
    assert(s.Request(149));
    caps = s.Reply<DeviceCapabilitiesResponse>(150);
    assert(caps.sendspin().client_id() == s.state.sendspin_client_id);
    assert(caps.sendspin().feature_flags() == 0);
    assert(s.Request(159));
    const auto token = s.Reply<SendspinPairingTokenResponse>(160);
    assert(token.status() == 2 && token.token().empty());
    assert(s.Request(89, "\x08\x01") && s.conn.voice_subscribed());
    assert(s.Request(89) && !s.conn.voice_subscribed());
    TestDiagnostic(s);
    assert(!s.Request(1) && s.setups == 1);
}
}  // namespace

int main() {
    lva::satellite::QuietSpeech speech;
    const std::vector<std::int16_t> silence(320*32), quiet(320*12, 180), loud(320*3, 3000);
    speech.Add(silence.data(), silence.size());
    assert(!speech.Quiet() && !speech.Ended());
    speech.Add(quiet.data(), quiet.size());
    assert(speech.Quiet() && !speech.Ended());
    speech.Add(silence.data(), silence.size()-1);
    assert(!speech.Ended());
    speech.Add(silence.data(), 1);
    assert(speech.Ended());
    speech.Add(loud.data(), loud.size());
    assert(!speech.Quiet() && !speech.Ended());
    TestBoardConfig();
    TestWifi();
    TestVoiceRouting();
    TestKeepalive();
    for (auto id : {3, 149, 159}) {
        Session s;
        assert(!s.Request(id) && !s.conn.authenticated());
    }
    Test("CMCC-S1", "02:00:00:00:b0:63", true);
    Test("CMCC-S1", "02:00:00:00:96:57", false);
    Test("CMCC-SL1", "02:00:00:00:00:13", false);
    Test("MINI-S1", "02:00:00:00:00:14", false);
    std::puts("PASS: CMCC handshake, keepalive, identity, Web UI, Wi-Fi IP/SSID, multi-client voice and Sendspin");
}
