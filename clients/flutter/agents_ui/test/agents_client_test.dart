import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter_test/flutter_test.dart';

/// Protocol fixture (agents-terminal docs/fixtures/state.json, verbatim).
final _fixture = File('test/fixtures/agents_state.json').readAsStringSync();

void main() {
  test('an agent lost with tmux says so on its tile and card', () {
    final fixture = jsonDecode(_fixture) as Map<String, dynamic>;
    final first = (fixture['agents'] as List).first as Map<String, dynamic>;
    first.addAll({'status': 'exited', 'lost': true, 'resumable': true});
    final s = AgentsState.fromJson(fixture);
    final a = s.agents.first;
    expect(a.lost, isTrue);
    expect(agentMetaLine(a, s), 'lost with tmux');
    expect(agentPillLabel(a, s), startsWith('lost with tmux · '));
  });

  test('only subagents at work: the tile counts them', () {
    final fixture = jsonDecode(_fixture) as Map<String, dynamic>;
    final first = (fixture['agents'] as List).first as Map<String, dynamic>;
    first.addAll({
      'status': 'running',
      'activity': {'tool': 'Task', 'detail': '3 subagents working'},
    });
    final s = AgentsState.fromJson(fixture);
    expect(s.agents.first.subagents, hasLength(3));
    expect(agentMetaLine(s.agents.first, s), startsWith('3 subagents · '));
  });

  group('SseParser', () {
    test('parses a state frame and skips ping comments', () {
      final p = SseParser();
      final evs = p.add(': ping\n\nevent: state\ndata: {"a":1}\n\n: ping\n\n');
      expect(evs, hasLength(1));
      expect(evs.single.event, 'state');
      expect(evs.single.data, '{"a":1}');
    });

    test('joins multi-line data with newlines; strips one leading space', () {
      final p = SseParser();
      final evs = p.add('event: state\ndata: {\ndata:  "x": 1\ndata: }\n\n');
      expect(evs.single.data, '{\n "x": 1\n}');
    });

    test('frames split at arbitrary points, CRLF split across chunks', () {
      const wire =
          'event: state\r\ndata: {"agents":[]}\r\n\r\n'
          'data: second\r\n\r\n';
      for (var cut = 1; cut < wire.length; cut++) {
        final p = SseParser();
        final evs = [
          ...p.add(wire.substring(0, cut)),
          ...p.add(wire.substring(cut)),
        ];
        expect(evs.map((e) => '${e.event}|${e.data}'), [
          'state|{"agents":[]}',
          'message|second',
        ], reason: 'cut at $cut');
      }
    });

    test('one byte at a time', () {
      final p = SseParser();
      final evs = <SseEvent>[];
      for (final ch in 'id: 7\nevent: state\ndata: hi\n\n'.split('')) {
        evs.addAll(p.add(ch));
      }
      expect(evs.single.data, 'hi');
      expect(evs.single.id, '7');
    });

    test('a frame without data is not dispatched; event type resets', () {
      final p = SseParser();
      expect(p.add('event: state\n\n'), isEmpty);
      expect(p.add('data: x\n\n').single.event, 'message');
    });

    test('lone CR line endings', () {
      final p = SseParser();
      expect(p.add('event: state\rdata: y\r\r').single.data, 'y');
    });
  });

  group('Backoff', () {
    test('1s -> 2s -> 4s -> 8s -> 10s cap, reset to 1s', () {
      final b = Backoff();
      expect(
        [for (var i = 0; i < 7; i++) b.next().inSeconds],
        [1, 2, 4, 8, 10, 10, 10],
      );
      b.reset();
      expect(b.next(), const Duration(seconds: 1));
    });
  });

  group('fingerprint', () {
    final digest = sha256.convert(utf8.encode('cert')).bytes;
    final hex = digest.map((b) => b.toRadixString(16).padLeft(2, '0')).join();
    final colon = [
      for (var i = 0; i < hex.length; i += 2)
        hex.substring(i, i + 2).toUpperCase(),
    ].join(':');

    test('normalizes prefix, case, colons and spaces', () {
      for (final form in [
        'sha256:$colon',
        'SHA256:${colon.toLowerCase()}',
        hex,
        hex.toUpperCase(),
        '  sha256:${colon.replaceAll(':', ' ')}  ',
        'SHA256 Fingerprint=$colon'.replaceFirst(
          'SHA256 Fingerprint=',
          'sha256:',
        ),
      ]) {
        expect(parseFingerprint(form), digest, reason: form);
      }
      expect(formatFingerprint(digest), 'sha256:$colon');
    });

    test('rejects malformed values', () {
      for (final bad in [
        '',
        'sha256:',
        'sha256:AB:CD',
        '${hex}00',
        'zz${hex.substring(2)}',
      ]) {
        expect(parseFingerprint(bad), isNull, reason: bad);
      }
    });

    test('matches only the exact certificate', () {
      expect(fingerprintMatches(utf8.encode('cert'), digest), isTrue);
      expect(fingerprintMatches(utf8.encode('cert2'), digest), isFalse);
      expect(
        fingerprintMatches(utf8.encode('cert'), digest.sublist(1)),
        isFalse,
      );
    });
  });

  group('AgentsConfig', () {
    final fp = 'sha256:${List.filled(32, 'AB').join(':')}';
    const pemCert =
        '-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----';
    const pemKey =
        '-----BEGIN PRIVATE KEY-----\nAA==\n-----END PRIVATE KEY-----';
    Map<String, dynamic> bundle([Map<String, dynamic> over = const {}]) => {
      'name': 'desk-panel',
      'url': 'https://192.0.2.10:7341/',
      'ca': pemCert,
      'cert': pemCert,
      'key': pemKey,
      'fingerprint': fp,
      ...over,
    };

    test('a bundle parses, normalizes the url and validates', () {
      final c = AgentsConfig.fromJson(bundle());
      expect(c.url.toString(), 'https://192.0.2.10:7341');
      expect(c.name, 'desk-panel');
      expect(c.isLocal, isFalse);
      expect(
        c.endpoint(['v1', 'agents', 'a/b', 'answer']).toString(),
        'https://192.0.2.10:7341/v1/agents/a%2Fb/answer',
      );
      // Round trip through the panel's own file.
      expect(AgentsConfig.fromJson(c.toJson()).toJson(), c.toJson());
      for (final bad in [
        {'url': 'http://x:1'},
        {'ca': ''},
        {'cert': 'nope'},
        {'key': pemCert},
        {'fingerprint': 'sha256:AB'},
      ]) {
        expect(
          () => AgentsConfig.fromJson(bundle(bad)),
          throwsFormatException,
          reason: '$bad',
        );
      }
      // The fingerprint is optional.
      expect(
        AgentsConfig.fromJson(bundle({'fingerprint': null})).fingerprint,
        isNull,
      );
    });

    test('load: AGENTS_CONFIG, then the paths, else unconfigured', () async {
      final tmp = await Directory.systemTemp.createTemp('agentscfg');
      addTearDown(() => tmp.delete(recursive: true));
      final file = File('${tmp.path}/agents.json')
        ..writeAsStringSync(jsonEncode(bundle({'url': 'https://mac:7341'})));

      var (cfg, why) = AgentsConfig.load(
        env: const {},
        paths: ['${tmp.path}/none.json'],
      );
      expect(cfg, isNull);
      expect(why, isNull);

      (cfg, why) = AgentsConfig.load(env: const {}, paths: [file.path]);
      expect(cfg!.url.host, 'mac');

      (cfg, why) = AgentsConfig.load(
        env: {'AGENTS_CONFIG': file.path, 'HOME': '/nope'},
      );
      expect(cfg!.url.host, 'mac');

      // An old token-style file says to pair again.
      file.writeAsStringSync(
        '{"url": "https://mac:7341", "token": "t", "fingerprint": "$fp"}',
      );
      (cfg, why) = AgentsConfig.load(env: const {}, paths: [file.path]);
      expect(cfg, isNull);
      expect(why, contains('pair again'));
    });

    test('localAgentsConfig finds the daemon socket', () async {
      final tmp = await Directory.systemTemp.createTemp('agentshome');
      addTearDown(() => tmp.delete(recursive: true));
      var (cfg, why) = localAgentsConfig(env: {'AGENTSTERM_HOME': tmp.path});
      expect(cfg, isNull);
      expect(why, contains('not running'));
      final server = await HttpServer.bind(
        InternetAddress(
          '${tmp.path}/agentd.sock',
          type: InternetAddressType.unix,
        ),
        0,
      );
      addTearDown(server.close);
      (cfg, why) = localAgentsConfig(env: {'AGENTSTERM_HOME': tmp.path});
      expect(cfg!.isLocal, isTrue);
      expect(cfg.socketPath, '${tmp.path}/agentd.sock');
    });

    test(
      'a deep data dir puts the socket in the temp dir, as agentctl does',
      () {
        expect(
          daemonSocketPath('/home/someone/.local/share/agents-terminal'),
          '/home/someone/.local/share/agents-terminal/agentd.sock',
        );
        // The same name backend/internal/infrastructure/paths.Socket picks: the first 4 bytes
        // of sha256(dataDir), in the temp dir without its trailing slash.
        final deep = '/x/${'d' * 100}';
        expect(
          daemonSocketPath(deep, env: {'TMPDIR': '/var/tmp/'}),
          '/var/tmp/agentsterm-59625981.sock',
        );
        expect(
          daemonSocketPath(deep, env: const {}),
          '/tmp/agentsterm-59625981.sock',
        );
      },
    );
  });

  group('model', () {
    test(
      'an agent in Orca is neither a Codex thread nor a watched session',
      () {
        final s = AgentsState.fromJson({
          'agents': [
            {
              'id': 'o1',
              'status': 'running',
              'tool': 'claude',
              'external': true,
              'app': 'orca',
            },
            {'id': 'l1', 'status': 'idle', 'tool': 'claude', 'external': true},
            {'id': 'c1', 'status': 'idle', 'tool': 'codex', 'external': true},
          ],
        });
        final [orca, watched, codex] = s.agents;
        expect(
          (orca.inApp, orca.watched, orca.codexThread),
          (true, false, false),
        );
        expect((watched.inApp, watched.watched), (false, true));
        expect(codex.codexThread, isTrue);
      },
    );

    test('queued: prompts waiting for the turn to end, 0 when missing', () {
      final s = AgentsState.fromJson({
        'agents': [
          {'id': 'a1', 'slot': 0, 'status': 'running', 'queued': 2},
          {'id': 'a2', 'slot': 1, 'status': 'idle'},
        ],
      });
      expect(s.agents.map((a) => a.queued).toList(), [2, 0]);
    });

    test('account: parsed when set, null while only one is set up', () {
      final s = AgentsState.fromJson({
        'agents': [
          {
            'id': 'a1',
            'slot': 0,
            'status': 'idle',
            'tool': 'claude',
            'account': {'name': 'work', 'color': 'yellow'},
          },
          {'id': 'a2', 'slot': 1, 'status': 'idle', 'tool': 'claude'},
          {
            'id': 'a3',
            'slot': 2,
            'status': 'idle',
            'tool': 'claude',
            'app': 'orca',
            'external': true,
            'account': {'name': 'work', 'color': 'yellow'},
          },
          {
            'id': 'a4',
            'slot': 3,
            'status': 'idle',
            'tool': 'claude',
            'account': {'color': 'blue'},
          },
        ],
      });
      final [withAcc, without, orca, nameless] = s.agents;
      expect(
        withAcc.account,
        const AgentAccount(name: 'work', color: 'yellow'),
      );
      expect(withAcc.canHandoff, isTrue);
      expect(without.account, isNull);
      expect(without.canHandoff, isFalse);
      expect(orca.canHandoff, isTrue); // a copy starts on the deck
      expect(nameless.account, isNull);
    });

    test('the embedded demo fleet is the protocol fixture', () {
      expect(jsonDecode(agentsDemoStateJson), jsonDecode(_fixture));
    });

    test('fixture parses: 11 agents by slot, prompts, errors', () {
      final s = AgentsState.fromJson(jsonDecode(_fixture));
      expect(s.agents, hasLength(11));
      // checkout-api has three subagents at work; the rest none.
      final subs = s.agents.first.subagents;
      expect(subs.map((x) => x.tool), ['Grep', 'Edit', 'WebFetch']);
      expect(subs.first.title, 'map the payment retry paths');
      expect(subs.first.type, 'Explore');
      expect(s.agents.skip(1).every((a) => a.subagents.isEmpty), isTrue);
      // Slots can leave gaps: scratch sits alone in the bottom-right corner.
      expect(s.agents.map((a) => a.slot), [
        ...List.generate(9, (i) => i),
        10,
        15,
      ]);
      expect(s.server.name, 'workstation');
      expect(s.waitingCount, 2);
      final network = s.byId('h0m3l4')!;
      expect(network.waiting!.kind, PromptKind.permission);
      expect(network.waiting!.options.first.primary, isTrue);
      expect(s.byId('1nfr4t')!.errorMessage, 'api 529 overloaded · retrying');
      expect(s.byId('t3st5a')!.focused, isTrue);
    });

    test('meta lines per status', () {
      final s = AgentsState.fromJson(jsonDecode(_fixture));
      final now = s.receivedAt;
      String meta(String id) => agentMetaLine(s.byId(id)!, s, now);
      expect(meta('k3f9a2'), 'edit · 41% ctx');
      expect(meta('fw0t4x'), 'plan · 27% ctx'); // TodoWrite
      expect(meta('h0m3l4'), 'allow bash?');
      expect(meta('4uthfl'), 'pick 1 of 3');
      expect(meta('d0cs1t'), 'hungry · feed me'); // finished, not yet reviewed
      expect(meta('h4ptic'), 'done · 0s ago');
      expect(meta('1nfr4t'), 'api 529 overloaded · retrying');
    });

    test('durations follow the daemon clock, not ours', () {
      final s = AgentsState.fromJson(
        jsonDecode(_fixture),
        receivedAt: DateTime.utc(2030),
      ); // panel clock far off
      final a = s.byId('k3f9a2')!; // statusSince == server.time
      expect(
        s.inStatus(a, DateTime.utc(2030).add(const Duration(minutes: 38))),
        const Duration(minutes: 38),
      );
      expect(
        agentPillLabel(a, s, DateTime.utc(2030, 1, 1, 0, 38)),
        'running · 38m',
      );
    });

    test('last active, on the daemon clock', () {
      final j = jsonDecode(_fixture) as Map<String, dynamic>;
      final server = DateTime.parse((j['server'] as Map)['time'] as String);
      final agents = (j['agents'] as List).cast<Map<String, dynamic>>();
      agents[0]['lastActive'] = server
          .subtract(const Duration(days: 2, hours: 1))
          .toIso8601String();
      agents[1]['lastActive'] = server
          .subtract(const Duration(seconds: 20))
          .toIso8601String();
      final s = AgentsState.fromJson(j, receivedAt: DateTime.utc(2030));
      final at = DateTime.utc(2030);
      expect(s.agents[0].lastActive, isNotNull);
      expect(s.lastActiveText(s.agents[0], at), 'last active 2d ago');
      expect(s.lastActiveText(s.agents[1], at), 'last active just now');
      expect(s.agents[2].lastActive, isNull);
      expect(s.lastActiveText(s.agents[2], at), '');
    });

    test('compact counts and paths', () {
      expect([900, 1500, 84000, 410000, 1000000, 3100000].map(compactCount), [
        '900',
        '1.5k',
        '84k',
        '410k',
        '1m',
        '3.1m',
      ]);
      expect(tildePath('/Users/x/dev/checkout-api'), '~/dev/checkout-api');
      expect(tildePath('/home/rpi/a'), '~/a');
      expect(tildePath('/srv/a'), '/srv/a');
      expect(shortDuration(const Duration(minutes: 65)), '1h');
    });

    test('garbage is a FormatException, missing fields degrade', () {
      expect(() => AgentsState.fromJson('nope'), throwsFormatException);
      final s = AgentsState.fromJson({
        'agents': [
          {'id': 'x', 'status': 'brand-new'},
        ],
      });
      expect(s.agents.single.status, AgentStatus.unknown);
      expect(s.agents.single.contextFraction, 0);
    });
  });

  group('HttpAgentsClient', () {
    late Directory tmp;
    late HttpServer server;
    late HttpServer local;
    late Map<String, String> pem;
    late String serverFp;
    final answers = <Map<String, dynamic>>[];
    var answerStatus = 204;
    var rejectAll = false;
    final streams = <HttpResponse>[];

    // A CA, a server certificate for 127.0.0.1 and a device certificate
    // signed by it, and a device certificate from another CA: test-only
    // fixtures (test/fixtures/pki/generate.sh).
    Future<void> makePki() async {
      for (final f in Directory('test/fixtures/pki').listSync()) {
        if (f is File && !f.path.endsWith('.sh')) {
          f.copySync('${tmp.path}/${f.uri.pathSegments.last}');
        }
      }
      pem = {
        for (final f in ['ca', 'other', 'server', 'panel', 'stranger'])
          for (final ext in ['pem', 'key'])
            '$f.$ext': File('${tmp.path}/$f.$ext').readAsStringSync(),
      };
      final der = base64.decode(
        pem['server.pem']!
            .split('\n')
            .where((l) => l.isNotEmpty && !l.startsWith('-----'))
            .join(),
      );
      serverFp = formatFingerprint(sha256.convert(der).bytes);
    }

    Future<void> handle(HttpRequest req, {required bool tls}) async {
      final res = req.response;
      if (rejectAll || (tls && req.certificate == null)) {
        res.statusCode = 401;
        res.write('{"error":"this device isn\'t paired"}');
        return res.close();
      }
      if (req.uri.path == '/v1/events') {
        res.headers.contentType = ContentType(
          'text',
          'event-stream',
          charset: 'utf-8',
        );
        res.bufferOutput = false;
        streams.add(res);
        res.write(
          ': ping\n\nevent: state\ndata: ${_fixture.replaceAll('\n', '\ndata: ')}\n\n',
        );
        await res.flush();
        return; // held open
      }
      if (req.uri.path == '/v1/agents/h0m3l4/answer' && req.method == 'POST') {
        answers.add(
          jsonDecode(await utf8.decoder.bind(req).join())
              as Map<String, dynamic>,
        );
        res.statusCode = answerStatus;
        if (answerStatus == 409) res.write('{"error":"prompt changed"}');
        return res.close();
      }
      if (req.uri.path.endsWith('/pet/hatch') && req.method == 'POST') {
        if (req.uri.path == '/v1/agents/h0m3l4/pet/hatch') {
          res.statusCode = 204;
        } else {
          res.statusCode = 409;
          res.write('{"error":"this pet isn\'t an egg ready to hatch"}');
        }
        return res.close();
      }
      if (req.uri.path == '/v1/accounts') {
        res.write(
          '{"accounts":[{"name":"personal","color":"teal"},'
          '{"name":"work","color":"yellow","default":true}]}',
        );
        return res.close();
      }
      if (req.uri.path == '/v1/agents/h0m3l4/handoff' && req.method == 'POST') {
        final body =
            jsonDecode(await utf8.decoder.bind(req).join())
                as Map<String, dynamic>;
        if (body['account'] == 'work') {
          res.write('{"id":"n3w1d0"}');
        } else {
          res.statusCode = 400;
          res.write('{"error":"no such account"}');
        }
        return res.close();
      }
      res.statusCode = 404;
      await res.close();
    }

    setUpAll(() async {
      tmp = await Directory.systemTemp.createTemp('agentstls');
      await makePki();
      final ctx = SecurityContext(withTrustedRoots: false)
        ..useCertificateChainBytes(utf8.encode(pem['server.pem']!))
        ..usePrivateKeyBytes(utf8.encode(pem['server.key']!))
        ..setTrustedCertificatesBytes(utf8.encode(pem['ca.pem']!));
      server = await HttpServer.bindSecure(
        InternetAddress.loopbackIPv4,
        0,
        ctx,
        requestClientCertificate: true,
      );
      server.listen((r) => handle(r, tls: true));
      local = await HttpServer.bind(
        InternetAddress(
          '${tmp.path}/agentd.sock',
          type: InternetAddressType.unix,
        ),
        0,
      );
      local.listen((r) => handle(r, tls: false));
    });

    tearDownAll(() async {
      for (final s in streams) {
        try {
          await s.close();
        } catch (_) {}
      }
      await server.close(force: true);
      await local.close(force: true);
      await tmp.delete(recursive: true);
    });

    AgentsConfig cfg({
      String host = '127.0.0.1',
      String device = 'panel',
      String ca = 'ca',
      String? fingerprint,
    }) => AgentsConfig.fromJson({
      'name': device,
      'url': 'https://$host:${server.port}',
      'ca': pem['$ca.pem'],
      'cert': pem['$device.pem'],
      'key': pem['$device.key'],
      'fingerprint': ?fingerprint,
    });

    Future<AgentsSnapshot> until(
      HttpAgentsClient c,
      bool Function(AgentsSnapshot) ok,
    ) async {
      final end = DateTime.now().add(const Duration(seconds: 10));
      while (!ok(c.snapshot.value)) {
        if (DateTime.now().isAfter(end)) {
          fail(
            'timed out at ${c.snapshot.value.link} ${c.snapshot.value.problem}',
          );
        }
        await Future<void>.delayed(const Duration(milliseconds: 20));
      }
      return c.snapshot.value;
    }

    test(
      'device certificate: streams state, posts answers, maps 409',
      () async {
        final c = HttpAgentsClient(loadConfig: () => (cfg(), null));
        addTearDown(c.dispose);
        final s = await until(c, (s) => s.link == AgentsLink.connected);
        expect(s.state!.agents, hasLength(11));

        answerStatus = 204;
        expect((await c.answer('h0m3l4', 'p17', '1')).isOk, isTrue);
        expect(answers.last, {'promptId': 'p17', 'key': '1'});

        answerStatus = 409;
        final r = await c.answer('h0m3l4', 'p16', '1');
        expect(r.kind, AgentsResultKind.conflict);
        answerStatus = 204;
      },
    );

    test('accounts and handoff', () async {
      final c = HttpAgentsClient(loadConfig: () => (cfg(), null));
      addTearDown(c.dispose);
      await until(c, (s) => s.link == AgentsLink.connected);

      expect(await c.accounts(), const [
        AgentAccount(name: 'personal', color: 'teal'),
        AgentAccount(name: 'work', color: 'yellow', isDefault: true),
      ]);

      final ok = await c.handoff('h0m3l4', 'work');
      expect((ok.isOk, ok.message), (true, 'n3w1d0'));
      final bad = await c.handoff('h0m3l4', 'nope');
      expect(
        (bad.kind, bad.message),
        (AgentsResultKind.rejected, 'no such account'),
      );
    });

    test('hatch a ready egg', () async {
      final c = HttpAgentsClient(loadConfig: () => (cfg(), null));
      addTearDown(c.dispose);
      await until(c, (s) => s.link == AgentsLink.connected);
      expect((await c.hatch('h0m3l4')).isOk, isTrue);
      final no = await c.hatch('k3f9a2');
      expect(
        (no.kind, no.message),
        (AgentsResultKind.conflict, "this pet isn't an egg ready to hatch"),
      );
    });

    test(
      'a host the certificate doesn\'t name: only the pinned fingerprint',
      () async {
        // "localhost" isn't in the server certificate (only 127.0.0.1).
        final pinned = HttpAgentsClient(
          loadConfig: () =>
              (cfg(host: 'localhost', fingerprint: serverFp), null),
        );
        addTearDown(pinned.dispose);
        await until(pinned, (s) => s.link == AgentsLink.connected);

        final unpinned = HttpAgentsClient(
          loadConfig: () => (cfg(host: 'localhost'), null),
          backoff: Backoff(initial: const Duration(milliseconds: 50)),
        );
        addTearDown(unpinned.dispose);
        final s = await until(unpinned, (s) => s.link == AgentsLink.offline);
        expect(s.problem, 'certificate mismatch');
      },
    );

    test('a server from another CA is refused', () async {
      final c = HttpAgentsClient(
        loadConfig: () => (cfg(ca: 'other'), null),
        backoff: Backoff(initial: const Duration(milliseconds: 50)),
      );
      addTearDown(c.dispose);
      final s = await until(c, (s) => s.link == AgentsLink.offline);
      expect(s.problem, 'certificate mismatch');
      expect(s.state, isNull);
      expect((await c.focus('h0m3l4')).kind, AgentsResultKind.failed);
    });

    test('a device certificate from another CA never gets in', () async {
      final c = HttpAgentsClient(
        loadConfig: () => (cfg(device: 'stranger'), null),
        backoff: Backoff(initial: const Duration(milliseconds: 50)),
      );
      addTearDown(c.dispose);
      final s = await until(c, (s) => s.link == AgentsLink.offline);
      expect(s.state, isNull);
    });

    test('an unpaired device reads as such', () async {
      rejectAll = true;
      addTearDown(() => rejectAll = false);
      final c = HttpAgentsClient(
        loadConfig: () => (cfg(), null),
        backoff: Backoff(initial: const Duration(milliseconds: 50)),
      );
      addTearDown(c.dispose);
      final s = await until(c, (s) => s.link == AgentsLink.offline);
      expect(s.problem, startsWith('not paired'));
    });

    test('the local unix socket: no TLS, no network', () async {
      final c = HttpAgentsClient(
        loadConfig: () => (AgentsConfig.unix('${tmp.path}/agentd.sock'), null),
      );
      addTearDown(c.dispose);
      final s = await until(c, (s) => s.link == AgentsLink.connected);
      expect(s.state!.agents, hasLength(11));
      expect((await c.answer('h0m3l4', 'p17', '2')).isOk, isTrue);
      expect(answers.last, {'promptId': 'p17', 'key': '2'});
    });

    test(
      'silence past the watchdog drops the link, keeping the last state',
      () async {
        final c = HttpAgentsClient(
          loadConfig: () => (cfg(), null),
          silenceTimeout: const Duration(milliseconds: 300),
          backoff: Backoff(initial: const Duration(seconds: 5)),
        );
        addTearDown(c.dispose);
        await until(c, (s) => s.link == AgentsLink.connected);
        final s = await until(c, (s) => s.link == AgentsLink.offline);
        expect(s.problem, 'stream went silent');
        expect(
          s.state!.agents,
          hasLength(11),
          reason: 'grid keeps the last fleet, dimmed',
        );
      },
    );

    test('no pairing values: unconfigured, then picks them up', () async {
      AgentsConfig? current;
      final c = HttpAgentsClient(
        loadConfig: () => (current, null),
        unconfiguredPoll: const Duration(milliseconds: 50),
      );
      addTearDown(c.dispose);
      await until(c, (s) => s.link == AgentsLink.unconfigured);
      current = cfg();
      await until(c, (s) => s.link == AgentsLink.connected);
    });
  });
}
