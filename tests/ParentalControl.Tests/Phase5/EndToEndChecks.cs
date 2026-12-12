using System.Buffers.Binary;
using System.Collections.Concurrent;
using System.Net;
using System.Net.Http.Json;
using System.Net.WebSockets;
using System.Text;
using System.Text.Json;
using Microsoft.Data.Sqlite;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Core.Vps;
using ParentalControl.Service;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase2c;
using ParentalControl.Tests.Phase4;

namespace ParentalControl.Tests.Phase5;

/// <summary>
/// Project 5 on this PC, whole chain: the real Go server (dev TLS on localhost, scratch data dir), the real tunnel worker and web
/// host with a scratch data dir, two linked children plus one unlinked, a virtual passkey for the parent, plain HTTP clients and
/// WebSockets for the phones. Chat is switched on through the PC (<c>fam.settings.set</c>). Skipped when go is missing.
/// Everything that talks to the VPS goes through the same routes the pages use.
/// </summary>
internal static class EndToEndChecks
{
    private const string KakakSid = "S-1-5-21-999999999-999999999-999999999-8501";
    private const string AdikSid = "S-1-5-21-999999999-999999999-999999999-8502";
    private const string CoverSid = "S-1-5-21-999999999-999999999-999999999-8503";

    /// <summary>Throws instead of ending the process, so the Go server is stopped and the scratch folder removed first.</summary>
    private static void Check(bool ok, string what)
    {
        if (!ok) throw new InvalidOperationException("Phase 5 end to end: " + what);
    }

    public static void Run()
    {
        if (!Phase4.EndToEndChecks.OnPath("go"))
        {
            Console.WriteLine("skipped: go not found");
            return;
        }
        RunAsync().GetAwaiter().GetResult();
        Console.WriteLine("✅ Phase 5 End To End Passed.");
    }

    private static async Task RunAsync()
    {
        var root = TestPaths.RepoRoot();
        var scratch = Directory.CreateDirectory(Path.Combine(Path.GetTempPath(), "pc-e2e5-" + Guid.NewGuid().ToString("N"))).FullName;
        var vpsData = Directory.CreateDirectory(Path.Combine(scratch, "vps")).FullName;
        var port = Phase4.EndToEndChecks.FreePort();
        var origin = $"https://localhost:{port}";
        var env = new Dictionary<string, string>
        {
            ["PCS_TLS_MODE"] = "dev", ["PCS_DOMAIN"] = "localhost", ["PCS_DATA_DIR"] = vpsData,
            ["PCS_HTTPS_ADDR"] = $"127.0.0.1:{port}", ["PCS_ORIGIN"] = origin, ["PCS_LOG_LEVEL"] = "warn",
        };

        var serverExe = Path.Combine(scratch, "pcserver.exe");
        var clientExe = Path.Combine(scratch, "e2eclient.exe");
        foreach (var (exe, pkg) in new[] { (serverExe, "./cmd/pcserver"), (clientExe, "./cmd/e2eclient") })
        {
            var build = Phase4.EndToEndChecks.Exec("go", ["build", "-o", exe, pkg], new(), Path.Combine(root, "server"), TimeSpan.FromMinutes(5));
            Check(build.Exit == 0, "go build " + pkg + ": " + build.Output);
        }

        var oldInsecure = Environment.GetEnvironmentVariable(VpsPairing.InsecureEnv);
        Environment.SetEnvironmentVariable(VpsPairing.InsecureEnv, "1");
        Phase4Host.Ensure();

        HttpClientHandler NewHandler(bool cookies) => new() { ServerCertificateCustomValidationCallback = (_, _, _, _) => true, AllowAutoRedirect = false, UseCookies = cookies };
        HttpClient NewClient(HttpClientHandler h) => new(h, false) { BaseAddress = new Uri(origin), Timeout = TimeSpan.FromSeconds(20) };
        using var anonH = NewHandler(false); using var anon = NewClient(anonH);
        using var kakakH = NewHandler(true); using var kakakPhone = NewClient(kakakH);
        using var kakak2H = NewHandler(true); using var kakakPhone2 = NewClient(kakak2H);
        using var adikH = NewHandler(true); using var adikPhone = NewClient(adikH);
        using var coverH = NewHandler(true); using var coverPhone = NewClient(coverH);
        using var pcH = NewHandler(true); using var pcBrowser = NewClient(pcH);

        // A fresh scratch VPS numbers its queue from 1 again; the earlier checks in this run already used those numbers on this PC.
        using (var c = DatabaseManager.CreateConnection())
        {
            using var wipe = c.CreateCommand();
            wipe.CommandText = "DELETE FROM applied_queue";
            wipe.ExecuteNonQuery();
        }

        var kakak = UserRepository.Upsert(KakakSid, "E2EKakak", true);
        var adik = UserRepository.Upsert(AdikSid, "E2EAdik", true);
        var cover = UserRepository.Upsert(CoverSid, "E2ECover", true);
        var today = DateOnly.FromDateTime(DateTime.Now);
        var coverLimit = new LimitConfig { UserId = cover.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(0, 0), ScheduleEnd = new TimeOnly(23, 59) };
        LimitRepository.Upsert(coverLimit);
        SettingsRepository.SetLinkMode(CoverSid, LinkMode.Required);

        _callerSid = KakakSid;
        var oldCaller = LinkEndpoints.ResolveCallerSid;
        LinkEndpoints.ResolveCallerSid = _ => _callerSid;
        var oldReload = TunnelWorker.SettingsReload;
        TunnelWorker.SettingsReload = TimeSpan.FromMilliseconds(500);
        var oldCoalesce = Service.Chat.ChatBridge.Coalesce;
        var oldPoll = Service.Chat.ChatBridge.Poll;
        Service.Chat.ChatBridge.Coalesce = TimeSpan.FromMilliseconds(300);
        Service.Chat.ChatBridge.Poll = TimeSpan.FromSeconds(1);
        var oldVpsAlert = SettingsRepository.Get(SettingsRepository.KeyVpsAlertMinutes, "5");

        Phase4.EndToEndChecks.Proc? vps = null;
        TunnelWorker? worker = null;
        Ws? kakakWs = null, adikWs = null;
        try
        {
            vps = Phase4.EndToEndChecks.StartVps(serverExe, env, anon);
            var code = Phase4.EndToEndChecks.Exec(serverExe, ["pair", "--name", "Rumah"], env, scratch, TimeSpan.FromSeconds(30));
            Check(code.Exit == 0, "pcserver pair: " + code.Output);
            using (var http = VpsPairing.CreateHttpClient(origin))
            {
                var paired = await VpsPairing.PairAsync(http, origin, code.Output.Split('\n')[0].Trim(), "e2e5-pc", CancellationToken.None);
                Check(paired.Ok, "The PC pairs with the VPS: " + paired.Error);
            }
            worker = Phase4.EndToEndChecks.StartWorker();
            Phase4.EndToEndChecks.WaitFor(() => worker.Connected, "the tunnel connects", 30);

            // ---- The parent signs in with a virtual passkey ----
            var invite = Phase4.EndToEndChecks.Exec(serverExe, ["admin-invite"], env, scratch, TimeSpan.FromSeconds(30));
            Check(invite.Exit == 0, "pcserver admin-invite: " + invite.Output);
            var admin = new Phase4.EndToEndChecks.AdminClient(clientExe, origin, Path.Combine(scratch, "admin.json"));
            var enrol = admin.Enrol(invite.Output.Split('\n')[0].Trim());
            Check(enrol.Exit == 0, "Passkey enrol: " + enrol.Output);

            // ---- Two children link a phone each (the Agent API plays the Agent, the fake SID plays the Windows account) ----
            await LinkPhoneAsync(KakakSid, kakakPhone, origin, "Kakak phone");
            await LinkPhoneAsync(AdikSid, adikPhone, origin, "Adik phone");
            Phase4.EndToEndChecks.WaitFor(() => ChildLinkState.IsLinked(KakakSid) && ChildLinkState.IsLinked(AdikSid), "the PC learns both links", 30,
                () => $"kakak={ChildLinkState.IsLinked(KakakSid)} adik={ChildLinkState.IsLinked(AdikSid)} events=" + string.Join(",", EventRepository.GetEvents(DateTime.Now.AddMinutes(-10), DateTime.Now.AddMinutes(1)).Where(e => e.EventType == EventType.DEVICE_LINKED).Select(e => e.Details)));

            // ---- one app at "/": the same whether chat is on or off (the default itself: family/settings_test.go) ----
            SettingsRepository.Set("chat_enabled", "true");
            await worker.CallAsync("fam.settings.set", new { chatEnabled = true }, CancellationToken.None);
            Check(Loc(await kakakPhone.GetAsync("/")) == "/chat", "Chat on: a linked child lands on the app");
            SettingsRepository.Set("chat_enabled", "false");
            await worker.CallAsync("fam.settings.set", new { chatEnabled = false }, CancellationToken.None);
            Check(Loc(await kakakPhone.GetAsync("/")) == "/chat", "Chat off: a linked child still lands on the app (it hides its Chat tab)");
            Check(Loc(await kakakPhone.GetAsync("/request")) == "/chat#/fam", "Chat off: /request is the app's Waktu tab");
            Check((await kakakPhone.GetAsync("/api/chat/msgs?conv=1")).StatusCode == HttpStatusCode.Forbidden, "With chat off, the chat API is refused");
            SettingsRepository.Set("chat_enabled", "true");
            await worker.CallAsync("fam.settings.set", new { chatEnabled = true }, CancellationToken.None);
            Check(Loc(await kakakPhone.GetAsync("/")) == "/chat", "Chat on: a linked child lands on the app");
            Check(Loc(await anon.GetAsync("/")) == "/v/unlinked.html", "Chat on: a visitor with no identity lands on the unlinked page");
            Check(Loc(await kakakPhone.GetAsync("/request")) == "/chat#/fam", "Chat on: /request is the app's Waktu tab");
            Check(Loc(await kakakPhone.GetAsync("/v/unlinked.html")) == "/", "A linked child on the unlinked page is sent to /");
            Check((await anon.GetAsync("/v/login.html")).StatusCode == HttpStatusCode.OK, "A visitor who is not signed in still sees the login page");

            // ---- 1. Each child sees the group and their own direct chat ----
            kakakWs = await Ws.ConnectAsync(origin, kakakH.CookieContainer.GetCookieHeader(new Uri(origin)));
            adikWs = await Ws.ConnectAsync(origin, adikH.CookieContainer.GetCookieHeader(new Uri(origin)));
            var kReady = kakakWs.Wait(f => f.Type() == "ready", 15) ?? throw new InvalidOperationException("Kakak: no ready frame");
            var aReady = adikWs.Wait(f => f.Type() == "ready", 15) ?? throw new InvalidOperationException("Adik: no ready frame");
            Check(kReady.GetProperty("convs").GetArrayLength() == 2 && aReady.GetProperty("convs").GetArrayLength() == 2, "Each child sees the group and their own direct chat");
            Check(kReady.TryGetProperty("pcOnline", out var online) && online.GetBoolean(), "The ready frame says the PC is online");
            var kakakPerson = Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT id FROM chat_person WHERE ref='{KakakSid}'");
            var kDirect = Conv(kReady, "direct");
            var aDirect = Conv(aReady, "direct");
            var group = Conv(kReady, "group");
            Check(kDirect != aDirect && group == Conv(aReady, "group"), "Direct chats are separate, the group is shared");

            // ---- 2. A direct chat is private from the sibling ----
            kakakWs.Send(new { t = "send", conv = kDirect, clientId = "e2e5-halo-0001", kind = "text", body = "halo" });
            Check(kakakWs.Wait(f => f.Type() == "ack" && f.Str("clientId") == "e2e5-halo-0001", 10) is { } ack && !ack.TryGetProperty("err", out _), "The send is acknowledged");
            Thread.Sleep(1500);
            Check(!adikWs.Has(f => f.Type() == "msg" && f.ToString().Contains("halo", StringComparison.Ordinal)), "The sibling's socket never sees the direct chat");
            Check((await adikPhone.GetAsync($"/api/chat/msgs?conv={kDirect}")).StatusCode == HttpStatusCode.NotFound, "The sibling cannot read the direct chat over REST");
            var adikSend = await Post(adikPhone, origin, "/api/chat/msgs", new { conv = kDirect, clientId = "e2e5-sneak-001", kind = "text", body = "x" });
            Check(adikSend.Status is 403 or 404, "The sibling cannot post into it: " + adikSend.Status);

            // ---- 3. The admin reads every conversation ----
            var me = AdminCall(admin, "GET /api/chat/me");
            Check(me.Status == 200, "Admin chat/me: " + me.Status);
            var adminConvs = me.Body.GetProperty("convs").EnumerateArray().Select(c => c.GetProperty("id").GetInt64()).ToHashSet();
            Check(adminConvs.IsSupersetOf([kDirect, aDirect, group]), "Admin reads all: the group and every child's direct chat");
            var kList = AdminCall(admin, $"GET /api/chat/msgs?conv={kDirect}");
            Check(kList.Status == 200 && kList.Raw.Contains("halo", StringComparison.Ordinal), "Admin reads the child's direct messages");

            // ---- 4. Images: only members fetch them ----
            var up = await UploadAsync(kakakPhone, origin, kDirect, "e2e5-img-0001", WebP(64, 48));
            Check(up.Status == 200 && up.Body.TryGetProperty("imageId", out _), "A WebP upload is accepted: " + up.Status + " " + up.Raw);
            var imageId = up.Body.GetProperty("imageId").GetString()!;
            Check((await kakakPhone.GetAsync("/api/chat/img/" + imageId)).StatusCode == HttpStatusCode.OK, "The uploader fetches the image");
            Check((await adikPhone.GetAsync("/api/chat/img/" + imageId)).StatusCode == HttpStatusCode.NotFound, "A sibling gets 404 for the image");
            Check((await anon.GetAsync("/api/chat/img/" + imageId)).StatusCode == HttpStatusCode.Unauthorized, "No cookie, no image");

            // ---- 5. A retried message is created once (also ten at the same time) ----
            var tries = await Task.WhenAll(Enumerable.Range(0, 10).Select(_ => Post(kakakPhone, origin, "/api/chat/msgs", new { conv = kDirect, clientId = "e2e5-retry-001", kind = "text", body = "retry" })));
            Check(tries.All(t => t.Status == 200), "Every retry is answered");
            Check(tries.Select(t => t.Body.GetProperty("msg").GetProperty("id").GetInt64()).Distinct().Count() == 1, "Every retry gets the same message id");
            Check(Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM chat_msg WHERE client_id='e2e5-retry-001'") == 1, "Ten retries leave one message");

            // ---- 6. The PC goes off: pcOnline=false reaches the open socket, the ask waits as a queued card ----
            var framesBefore = kakakWs.Count;
            await worker.StopAsync(CancellationToken.None);
            worker = null;
            Check(kakakWs.Wait(f => f.Type() == "snapshot" && f.TryGetProperty("pcOnline", out var p) && !p.GetBoolean(), 30, framesBefore) != null,
                "The socket gets a snapshot with pcOnline=false when the PC disconnects");
            var ask = await Post(kakakPhone, origin, "/api/fam/ask", new { clientId = "e2e5-ask-0001", kind = "extra_time", minutes = 30, reason = "E2E homework" });
            Check(ask.Status == 202, "PC off: the ask is queued (" + ask.Status + " " + ask.Raw + ")");
            Check(Phase4.EndToEndChecks.VpsText(vpsData, $"SELECT group_concat(state) FROM fam_card WHERE kind='extra_time' AND child_person_id={kakakPerson}") == "queued", "The card is queued (cards: " + Phase4.EndToEndChecks.VpsText(vpsData, "SELECT group_concat(kind || ':' || state || ':' || ifnull(ref_id,'-') || ':' || child_person_id || ':' || id) FROM fam_card") + "; ask: " + ask.Raw + ")");
            var askAgain = await Post(kakakPhone, origin, "/api/fam/ask", new { clientId = "e2e5-ask-0001", kind = "extra_time", minutes = 30, reason = "E2E homework" });
            Check(askAgain.Status == 202 && Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT COUNT(*) FROM fam_card WHERE kind='extra_time' AND child_person_id={kakakPerson}") == 1, "A retried ask (same clientId) makes no second card");
            Check(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 0, "Nothing reached the PC while it was off");

            // ---- 7. The PC comes back: applied once, the same card goes pending ----
            framesBefore = kakakWs.Count;
            worker = Phase4.EndToEndChecks.StartWorker();
            Phase4.EndToEndChecks.WaitFor(() => worker.Connected, "the tunnel reconnects", 30);
            Phase4.EndToEndChecks.WaitFor(() => Phase4.EndToEndChecks.VpsText(vpsData, $"SELECT group_concat(state) FROM fam_card WHERE kind='extra_time' AND child_person_id={kakakPerson}") == "pending", "the queued card turns pending", 30,
                () => "cards: " + Phase4.EndToEndChecks.VpsText(vpsData, "SELECT group_concat(kind || ':' || state || ':' || ifnull(ref_id,'-') || ':seq' || ifnull(queue_seq,'-') || ':p' || child_person_id || ':id' || id) FROM fam_card")
                    + "; queue: " + Phase4.EndToEndChecks.VpsText(vpsData, "SELECT group_concat(seq || ':' || status || ':' || ifnull(code,'')) FROM queue"));
            Check(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1, "Applied once on the PC (count " + GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) + ", cards " + Phase4.EndToEndChecks.VpsText(vpsData, "SELECT group_concat(state || ':' || ifnull(ref_id,'-')) FROM fam_card") + ")");
            Thread.Sleep(1500);
            Check(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1 && Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT COUNT(*) FROM fam_card WHERE kind='extra_time' AND child_person_id={kakakPerson}") == 1, "Still one request and one card after the tunnel settled");
            Check(kakakWs.Wait(f => f.Type() == "snapshot" && f.TryGetProperty("pcOnline", out var p) && p.GetBoolean(), 30, framesBefore) != null, "pcOnline=true reaches the socket after the reconnect");

            // ---- 8. Partial approval end to end ----
            var cardId = Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT id FROM fam_card WHERE kind='extra_time' AND child_person_id={kakakPerson}");
            var decide = AdminCall(admin, $"POST /api/fam/card/{cardId}/decide {{\"action\":\"partial\",\"minutes\":15}}");
            Check(decide.Status == 200, "Admin decides partially: " + decide.Status + " " + decide.Raw);
            Check(UsageRepository.GetUsage(kakak.Id, today)?.BonusMinutes == 15, "The PC granted exactly 15 minutes");
            Check(Phase4.EndToEndChecks.VpsText(vpsData, $"SELECT state FROM fam_card WHERE id={cardId}") == "partial", "The card says partial");
            Check(kakakWs.Wait(f => f.Type() == "card" && f.TryGetProperty("card", out var c) && c.Str("state") == "partial", 15) != null, "The child's socket got the card update");
            var again = AdminCall(admin, $"POST /api/fam/card/{cardId}/decide {{\"action\":\"approve\",\"minutes\":30}}");
            Check(again.Status == 409 && UsageRepository.GetUsage(kakak.Id, today)?.BonusMinutes == 15, "A second tap grants nothing more");

            // ---- 9. A decision made elsewhere (the Telegram path) updates the card ----
            var adikAsk = await Post(adikPhone, origin, "/api/fam/ask", new { clientId = "e2e5-ask-0002", kind = "extra_time", minutes = 20, reason = "E2E project" });
            Check(adikAsk.Status is >= 200 and < 300, "PC on: the ask goes through (" + adikAsk.Status + " " + adikAsk.Raw + ")");
            var adikReq = GraceRequestRepository.GetTodayRequest(adik.Id, today) ?? throw new InvalidOperationException("The PC has no request for Adik");
            Phase4.EndToEndChecks.WaitFor(() => Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT COUNT(*) FROM fam_card WHERE ref_id='req-{adikReq.Id}'") == 1, "the online ask has one card", 15);
            var adikCard = Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT id FROM fam_card WHERE ref_id='req-{adikReq.Id}'");
            var decided = RequestDecision.Apply(adikReq.Id, true, 20, null, DateTime.Now);
            Check(decided.Outcome == RequestOutcome.Approved, "Decided on the PC (as Telegram would)");
            Phase4.EndToEndChecks.WaitFor(() => Phase4.EndToEndChecks.VpsText(vpsData, $"SELECT state FROM fam_card WHERE id={adikCard}") == "approved", "the chat card follows the decision", 15);
            var late = AdminCall(admin, $"POST /api/fam/card/{adikCard}/decide {{\"action\":\"approve\",\"minutes\":20}}");
            Check(late.Status == 409 && UsageRepository.GetUsage(adik.Id, today)?.BonusMinutes == 20, "An admin tap after Telegram grants nothing twice");

            // ---- 10. A second phone: pending card, approve revokes the old one ----
            var pending = await LinkPhoneAsync(KakakSid, kakakPhone2, origin, "Kakak second", expectPending: true);
            Check(pending, "The second phone waits for approval");
            var linkCard = Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT id FROM fam_card WHERE kind='link' AND state='pending'");
            Check((await kakakPhone2.GetAsync("/api/chat/me")).StatusCode == HttpStatusCode.Unauthorized, "A pending phone has no chat");
            Check((await kakakPhone.GetAsync("/api/chat/me")).StatusCode == HttpStatusCode.OK, "The first phone still works while the second waits");
            var approve = AdminCall(admin, $"POST /api/fam/card/{linkCard}/decide {{\"action\":\"approve\"}}");
            Check(approve.Status == 200, "Approve the second phone: " + approve.Status + " " + approve.Raw);
            Check((await kakakPhone2.GetAsync("/api/chat/me")).StatusCode == HttpStatusCode.OK, "The new phone works");
            Check((await kakakPhone.GetAsync("/api/chat/me")).StatusCode == HttpStatusCode.Unauthorized, "The old phone was signed out");
            Check(Phase4.EndToEndChecks.VpsQuery(vpsData, $"SELECT COUNT(*) FROM devices WHERE child_sid='{KakakSid}' AND kind='phone' AND status='active'") == 1, "One active phone per child");

            // ---- 11. An unlinked Required child: the cap and the cover, then the link reopens the full quota ----
            UsageRepository.SetUsage(cover.Id, today, 15);
            var usage = UsageRepository.GetUsage(cover.Id, today);
            Check(!ChildLinkState.IsLinked(CoverSid), "Precondition: the third child has no phone");
            Check(LinkRuntime.TunnelConnected, "Precondition: the tunnel is up, so the cap applies");
            Check(LinkEnforcement.CheckLimit(cover, coverLimit, usage) == LimitVerdict.Cover, "Unlinked and Required with 15 minutes used: cover, not the normal limit lock");
            Check(ChildAllowance.Total(cover, coverLimit.DailyMinutes, usage).Capped, "The allowance is capped");
            await LinkPhoneAsync(CoverSid, coverPhone, origin, "Cover phone");
            Phase4.EndToEndChecks.WaitFor(() => ChildLinkState.IsLinked(CoverSid), "the PC learns the third link", 30);
            usage = UsageRepository.GetUsage(cover.Id, today);
            Check(LinkEnforcement.CheckLimit(cover, coverLimit, usage) == LimitVerdict.Ok, "Linked: the cover is gone");
            Check(ChildAllowance.Total(cover, coverLimit.DailyMinutes, usage) == (120, false), "Linked: the quota is the normal one");

            // ---- 12. The Agent opens the chat with the Windows-session identity ----
            _callerSid = KakakSid;
            var open = await Phase4Host.Http.PostAsync("/api/agent/chat/open",
                new StringContent($$"""{"to":"chat","sid":"{{AdikSid}}","name":"E2EAdik"}""", Encoding.UTF8, "application/json"));
            var openText = await open.Content.ReadAsStringAsync();
            Check(open.IsSuccessStatusCode, "Agent chat/open: " + (int)open.StatusCode + " " + openText);
            var url = JsonDocument.Parse(openText).RootElement.GetProperty("url").GetString()!;
            Check(url.StartsWith(origin + "/pc#", StringComparison.Ordinal), "The PC session URL points at the VPS origin: " + url);
            var redeem = await Post(pcBrowser, origin, "/api/vps/pcsession/redeem", new { token = url[(url.IndexOf('#') + 1)..] });
            Check(redeem.Status == 200, "The PC session token redeems: " + redeem.Status + " " + redeem.Raw);
            var pcMe = await pcBrowser.GetAsync("/api/chat/me");
            var pcMeBody = JsonDocument.Parse(await pcMe.Content.ReadAsStringAsync()).RootElement;
            Check(pcMe.StatusCode == HttpStatusCode.OK && pcMeBody.GetProperty("name").GetString() == "E2EKakak" && pcMeBody.GetProperty("role").GetString() == "child",
                "The PC session is the TCP owner (Kakak), never the sibling named in the body");
            var reuse = await Post(new HttpClient(NewHandler(false)) { BaseAddress = new Uri(origin) }, origin, "/api/vps/pcsession/redeem", new { token = url[(url.IndexOf('#') + 1)..] });
            Check(reuse.Status != 200, "A PC session token works once");

            // ---- 13. Retention deletes the old and keeps the recent ----
            var old = DateTimeOffset.UtcNow.AddDays(-400).ToUnixTimeSeconds();
            VpsExec(vpsData, $"INSERT INTO chat_msg(conv_id, sender_id, kind, body, created_at) VALUES({group}, {kakakPerson}, 'text', 'E2E-OLD', {old})");
            var personsBefore = Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM chat_person");
            var devicesBefore = Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM devices");
            var run = AdminCall(admin, "POST /api/chat/admin/retention/run");
            Check(run.Status == 200 && run.Body.GetProperty("messagesDeleted").GetInt64() >= 1, "Retention ran: " + run.Raw);
            Check(Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM chat_msg WHERE body='E2E-OLD'") == 0, "The old message is gone");
            Check(Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM chat_msg WHERE body='halo'") == 1, "The recent message stays");
            Check(Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM chat_person") == personsBefore && Phase4.EndToEndChecks.VpsQuery(vpsData, "SELECT COUNT(*) FROM devices") == devicesBefore,
                "Retention never touches persons or devices");

            // ---- 14. The VPS monitor, with a fake clock and a fake Telegram sender ----
            SettingsRepository.Set(SettingsRepository.KeyVpsAlertMinutes, "5");
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageSince, "");
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageAlerted, "false");
            SettingsRepository.Set(SettingsRepository.KeyLanguagePreset, "id");
            var now = new DateTime(2026, 12, 12, 14, 0, 0);
            var sent = new List<string>();
            var live = worker;
            using var probe = new HttpClient(NewHandler(false)) { BaseAddress = new Uri(origin), Timeout = TimeSpan.FromSeconds(5) };
            var monitor = new VpsHealthMonitor(
                now: () => now,
                health: async () => { try { return (await probe.GetAsync("/healthz?deep=1")).IsSuccessStatusCode; } catch { return false; } },
                tunnelUp: () => live.Connected,
                hasInternet: () => Task.FromResult(true),
                sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });
            await monitor.CheckOnceAsync();
            Check(sent.Count == 0 && VpsHealthMonitor.CurrentOutage() == null, "VPS up: no outage");

            Phase4.EndToEndChecks.StopProc(vps);
            vps = null;
            Phase4.EndToEndChecks.WaitFor(() => !live.Connected, "the PC notices the VPS is gone", 30);
            await monitor.CheckOnceAsync();
            now = now.AddMinutes(4);
            await monitor.CheckOnceAsync();
            Check(sent.Count == 0, "Down for 4 minutes: no alert");
            now = now.AddMinutes(2);
            await monitor.CheckOnceAsync();
            Check(sent.Count == 1, "Down for 6 minutes: one alert");
            now = now.AddMinutes(54);
            await monitor.CheckOnceAsync();
            Check(sent.Count == 1, "Down for an hour: still one alert");

            vps = Phase4.EndToEndChecks.StartVps(serverExe, env, anon);
            Phase4.EndToEndChecks.WaitFor(() => live.Connected, "the tunnel reconnects after the VPS restarted", 90);
            now = now.AddMinutes(1);
            await monitor.CheckOnceAsync();
            Check(sent.Count == 2 && sent[1].Contains("menit", StringComparison.Ordinal), "The VPS is back: one recovery message with the length");
            await monitor.CheckOnceAsync();
            Check(sent.Count == 2 && VpsHealthMonitor.CurrentOutage() == null, "No second recovery message");
            Check(!string.Join(' ', sent).Contains("localhost", StringComparison.Ordinal), "The messages carry no address");
        }
        finally
        {
            kakakWs?.Dispose();
            adikWs?.Dispose();
            _adminSession?.Dispose();
            _adminSession = null;
            try { if (worker != null) worker.StopAsync(CancellationToken.None).GetAwaiter().GetResult(); } catch { }
            Phase4.EndToEndChecks.StopProc(vps);
            LinkEndpoints.ResolveCallerSid = oldCaller;
            TunnelWorker.SettingsReload = oldReload;
            Service.Chat.ChatBridge.Coalesce = oldCoalesce;
            Service.Chat.ChatBridge.Poll = oldPoll;
            SettingsRepository.Set("chat_enabled", "false");
            SettingsRepository.Set(SettingsRepository.KeyVpsAlertMinutes, oldVpsAlert);
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageSince, "");
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageAlerted, "false");
            VpsPairing.Disconnect();
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, "");
            foreach (var sid in new[] { KakakSid, AdikSid, CoverSid })
            {
                ChildLinkState.Set(sid, false);
                UserRepository.DeleteBySid(sid);
            }
            Environment.SetEnvironmentVariable(VpsPairing.InsecureEnv, oldInsecure);
            Phase4Host.Stop();
            try { Directory.Delete(scratch, true); } catch { }
        }
    }

    // ---- the pieces ----

    private static string _callerSid = KakakSid;

    private static string? Loc(HttpResponseMessage r) => r.Headers.Location?.OriginalString;

    private static long Conv(JsonElement ready, string kind) =>
        ready.GetProperty("convs").EnumerateArray().Single(c => c.GetProperty("kind").GetString() == kind).GetProperty("id").GetInt64();

    /// <summary>The Agent's "Hubungkan HP" for <paramref name="sid"/>, then the phone redeems it. Returns true when the phone is pending approval.</summary>
    private static async Task<bool> LinkPhoneAsync(string sid, HttpClient phone, string origin, string name, bool expectPending = false)
    {
        _callerSid = sid; // the Agent asks as this child
        var link = await Phase4.EndToEndChecks.StartLinkAsync();
        var token = link.Url[(link.Url.IndexOf('#') + 1)..];
        var res = await Post(phone, origin, "/api/vps/link/redeem", new { token, deviceName = name });
        Check(res.Status == 200, "The phone redeems the link for " + sid + ": " + res.Status + " " + res.Raw);
        var pending = res.Body.ValueKind == JsonValueKind.Object && res.Body.Str("status") == "pending";
        Check(pending == expectPending, $"{name}: pending={pending}, expected {expectPending}: {res.Raw}");
        return pending;
    }

    private sealed record Answer(int Status, JsonElement Body, string Raw);

    private static async Task<Answer> Post(HttpClient client, string origin, string path, object body)
    {
        Phase4.EndToEndChecks.Same(client, origin);
        var r = await client.PostAsJsonAsync(path, body);
        return await ReadAsync(r);
    }

    private static async Task<Answer> ReadAsync(HttpResponseMessage r)
    {
        var text = await r.Content.ReadAsStringAsync();
        JsonElement body = default;
        try { if (text.Length > 0) body = JsonDocument.Parse(text).RootElement.Clone(); } catch (JsonException) { }
        return new Answer((int)r.StatusCode, body, text);
    }

    /// <summary>One request as the signed-in parent, on one long-lived e2eclient (it signs in once; sign-in is rate limited).</summary>
    private static Answer AdminCall(Phase4.EndToEndChecks.AdminClient admin, string line)
    {
        _adminSession ??= new AdminSession(admin);
        var answer = _adminSession.Ask(line);
        var rest = answer[(answer.IndexOf("-> ", StringComparison.Ordinal) + 3)..];
        var space = rest.IndexOf(' ');
        var status = int.Parse(space < 0 ? rest : rest[..space]);
        var raw = space < 0 ? "" : rest[(space + 1)..];
        JsonElement body = default;
        try { if (raw.Length > 0) body = JsonDocument.Parse(raw).RootElement.Clone(); } catch (JsonException) { }
        return new Answer(status, body, raw);
    }

    private static AdminSession? _adminSession;

    private sealed class AdminSession : IDisposable
    {
        private readonly System.Diagnostics.Process _p;

        public AdminSession(Phase4.EndToEndChecks.AdminClient admin)
        {
            var info = new System.Diagnostics.ProcessStartInfo(admin.Exe) { UseShellExecute = false, RedirectStandardInput = true, RedirectStandardOutput = true, RedirectStandardError = true, CreateNoWindow = true };
            foreach (var a in new[] { "-origin", admin.Origin, "-state", admin.State, "script" }) info.ArgumentList.Add(a);
            _p = System.Diagnostics.Process.Start(info)!;
            _ = _p.StandardError.ReadToEndAsync();
        }

        public string Ask(string line)
        {
            _p.StandardInput.WriteLine(line);
            _p.StandardInput.Flush();
            var read = _p.StandardOutput.ReadLineAsync();
            Check(read.Wait(TimeSpan.FromSeconds(60)) && read.Result != null, "e2eclient answered " + line);
            return read.Result!;
        }

        public void Dispose()
        {
            try { _p.StandardInput.Close(); _p.WaitForExit(3000); if (!_p.HasExited) _p.Kill(true); } catch { }
            _p.Dispose();
        }
    }

    private static async Task<Answer> UploadAsync(HttpClient phone, string origin, long conv, string clientId, byte[] file)
    {
        Phase4.EndToEndChecks.Same(phone, origin);
        using var form = new MultipartFormDataContent
        {
            { new StringContent(conv.ToString()), "conv" },
            { new StringContent(clientId), "clientId" },
            { new ByteArrayContent(file), "file", "photo.webp" },
        };
        return await ReadAsync(await phone.PostAsync("/api/chat/images", form));
    }

    /// <summary>A header-only lossless WebP, which is all the server reads.</summary>
    private static byte[] WebP(int w, int h)
    {
        var v = (uint)(w - 1) | (uint)(h - 1) << 14;
        var data = new byte[5 + 63]; // even length: no RIFF pad byte
        data[0] = 0x2f;
        BinaryPrimitives.WriteUInt32LittleEndian(data.AsSpan(1), v);
        var chunk = new byte[8 + data.Length];
        Encoding.ASCII.GetBytes("VP8L").CopyTo(chunk, 0);
        BinaryPrimitives.WriteUInt32LittleEndian(chunk.AsSpan(4), (uint)data.Length);
        data.CopyTo(chunk, 8);
        var riff = new byte[12 + chunk.Length];
        Encoding.ASCII.GetBytes("RIFF").CopyTo(riff, 0);
        BinaryPrimitives.WriteUInt32LittleEndian(riff.AsSpan(4), (uint)(4 + chunk.Length));
        Encoding.ASCII.GetBytes("WEBP").CopyTo(riff, 8);
        chunk.CopyTo(riff, 12);
        return riff;
    }

    /// <summary>A write to the running VPS database (old rows for the retention check).</summary>
    private static void VpsExec(string dataDir, string sql)
    {
        using var c = new SqliteConnection($"Data Source={Path.Combine(dataDir, "pcserver.db")};Mode=ReadWrite;Pooling=False");
        c.Open();
        using var busy = c.CreateCommand();
        busy.CommandText = "PRAGMA busy_timeout=5000";
        busy.ExecuteNonQuery();
        using var cmd = c.CreateCommand();
        cmd.CommandText = sql;
        cmd.ExecuteNonQuery();
    }

    private static string Type(this JsonElement f) => f.Str("t");

    private static string Str(this JsonElement e, string name) =>
        e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";

    /// <summary>A phone's chat socket: every frame is kept, pings are answered, the checks look through what arrived.</summary>
    private sealed class Ws : IDisposable
    {
        private readonly ClientWebSocket _ws;
        private readonly CancellationTokenSource _cts = new();
        private readonly List<JsonElement> _frames = [];
        private readonly Task _pump;

        private Ws(ClientWebSocket ws)
        {
            _ws = ws;
            _pump = Task.Run(PumpAsync);
        }

        public static async Task<Ws> ConnectAsync(string origin, string cookie)
        {
            var ws = new ClientWebSocket();
            ws.Options.SetRequestHeader("Origin", origin);
            ws.Options.SetRequestHeader("Cookie", cookie);
            ws.Options.RemoteCertificateValidationCallback = (_, _, _, _) => true;
            using var limit = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            await ws.ConnectAsync(new Uri("wss://" + origin["https://".Length..] + "/ws/chat"), limit.Token);
            return new Ws(ws);
        }

        public int Count { get { lock (_frames) return _frames.Count; } }

        public bool Has(Func<JsonElement, bool> match) { lock (_frames) return _frames.Any(match); }

        /// <summary>The first frame at or after index <paramref name="from"/> that matches, waiting up to <paramref name="seconds"/>.</summary>
        public JsonElement? Wait(Func<JsonElement, bool> match, int seconds, int from = 0)
        {
            for (var i = 0; i < seconds * 20; i++)
            {
                lock (_frames)
                    for (var j = from; j < _frames.Count; j++)
                        if (match(_frames[j])) return _frames[j];
                Thread.Sleep(50);
            }
            return null;
        }

        public void Send(object frame) => SendText(JsonSerializer.Serialize(frame));

        private void SendText(string text) =>
            _ws.SendAsync(Encoding.UTF8.GetBytes(text), WebSocketMessageType.Text, true, _cts.Token).GetAwaiter().GetResult();

        private async Task PumpAsync()
        {
            var buffer = new byte[64 * 1024];
            try
            {
                while (_ws.State == WebSocketState.Open && !_cts.IsCancellationRequested)
                {
                    using var message = new MemoryStream();
                    WebSocketReceiveResult r;
                    do
                    {
                        r = await _ws.ReceiveAsync(buffer, _cts.Token);
                        if (r.MessageType == WebSocketMessageType.Close) return;
                        message.Write(buffer, 0, r.Count);
                    } while (!r.EndOfMessage);
                    var frame = JsonDocument.Parse(message.ToArray()).RootElement.Clone();
                    if (frame.Type() == "ping") { try { SendText("""{"t":"pong"}"""); } catch { } }
                    lock (_frames) _frames.Add(frame);
                }
            }
            catch (Exception e) when (e is OperationCanceledException or WebSocketException or ObjectDisposedException) { }
        }

        public void Dispose()
        {
            _cts.Cancel();
            try { _pump.Wait(2000); } catch { }
            _ws.Dispose();
        }
    }
}
