import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:synack_flutter/core/app_controller.dart';
import 'package:synack_flutter/l10n/strings.dart';
import 'package:synack_flutter/theme/synack_motion.dart';
import 'package:synack_flutter/theme/synack_theme.dart';
import 'package:synack_flutter/widgets/security_dialogs.dart';
import 'package:synack_flutter/widgets/synack_components.dart';

void main() {
  testWidgets('SynAck Swiss Light & Obsidian Dark core components render without overflow', (tester) async {
    for (final theme in [SynAckTheme.light(), SynAckTheme.dark()]) {
      for (final size in const [Size(1280, 800), Size(780, 640), Size(375, 812)]) {
        tester.view.physicalSize = size;
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.resetPhysicalSize);

        await tester.pumpWidget(
          MaterialApp(
            theme: theme,
            home: Scaffold(
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Row(
                      children: [
                        const SynAckMark(size: 28),
                        const SizedBox(width: 10),
                        Expanded(
                          child: SynAckSectionHeader(
                            code: '01',
                            title: '连接设备',
                            trailing: SynAckStatusPill(
                              label: 'IPv6 直连就绪',
                              dotColor: theme.extension<SynAckPalette>()!.success,
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 12),
                    const SynAckEncryptedBridge(
                      localName: 'Workstation-Win11',
                      peerName: 'NX721J',
                      peerFingerprint: 'A3F9-82C1',
                      connectionTier: 'IPv6 直连',
                    ),
                    const SizedBox(height: 12),
                    SynAckTopSegmentedNav(
                      selectedIndex: 0,
                      onSelect: (_) {},
                      items: const [
                        (label: '设备', badgeCount: 0),
                        (label: '群组', badgeCount: 1),
                        (label: '文件', badgeCount: 0),
                        (label: '设置', badgeCount: 0),
                      ],
                    ),
                    const SizedBox(height: 12),
                    const SynAckPulseDot(color: Colors.green, pulsing: false),
                  ],
                ),
              ),
              bottomNavigationBar: SynAckMobileBottomNav(
                selectedIndex: 0,
                onSelect: (_) {},
                items: const [
                  (label: '设备', icon: Icons.devices_outlined, activeIcon: Icons.devices_rounded, badgeCount: 0),
                  (label: '群组', icon: Icons.hub_outlined, activeIcon: Icons.hub_rounded, badgeCount: 2),
                  (label: '文件', icon: Icons.swap_horiz_rounded, activeIcon: Icons.swap_horiz_rounded, badgeCount: 0),
                  (label: '设置', icon: Icons.tune_outlined, activeIcon: Icons.tune_rounded, badgeCount: 0),
                ],
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
      }
    }
  });

  testWidgets('12-digit verification dialog enforces Accept/Reject only with zero skip backdoor', (tester) async {
    bool? decision;
    await tester.pumpWidget(
      MaterialApp(
        theme: SynAckTheme.light(),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: FilledButton(
                onPressed: () async {
                  decision = await showVerifyDialog(
                    context,
                    const VerifyPrompt(
                      requestId: 'req-1',
                      peerName: 'NX721J',
                      peerFingerprint: 'A3F9-82C1',
                      remoteAddr: '[240e:40c::1]:49152',
                      verificationCode: '123 456 789 012',
                      isLan: false,
                      keyChanged: false,
                    ),
                    S('zh'),
                  );
                },
                child: const Text('Open'),
              ),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();

    expect(find.text('123'), findsOneWidget);
    expect(find.text('012'), findsOneWidget);
    expect(find.text('拒绝'), findsOneWidget);
    expect(find.text('确认 / 接受'), findsOneWidget);
    expect(find.textContaining('跳过'), findsNothing);
    expect(find.textContaining('不再'), findsNothing);
    expect(find.textContaining('自动'), findsNothing);

    await tester.tap(find.text('确认 / 接受'));
    await tester.pumpAndSettle();
    expect(decision, isTrue);
  });

  testWidgets('Security dialog survives 2.0x text scale and reduced-motion without overflow', (tester) async {
    tester.view.physicalSize = const Size(360, 640);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);

    await tester.pumpWidget(
      MediaQuery(
        data: const MediaQueryData(
          size: Size(360, 640),
          textScaler: TextScaler.linear(2.0),
          disableAnimations: true,
        ),
        child: MaterialApp(
          theme: SynAckTheme.dark(),
          home: Builder(
            builder: (context) => Scaffold(
              body: Center(
                child: FilledButton(
                  onPressed: () {
                    showVerifyDialog(
                      context,
                      const VerifyPrompt(
                        requestId: 'req-2',
                        peerName: 'NX721J',
                        peerFingerprint: 'A3F9-82C1',
                        remoteAddr: '[240e:40c::1]:49152',
                        verificationCode: '987 654 321 000',
                        isLan: false,
                        keyChanged: true,
                      ),
                      S('zh'),
                    );
                  },
                  child: const Text('Open'),
                ),
              ),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(find.text('确认 / 接受'), findsOneWidget);
    expect(find.text('拒绝'), findsOneWidget);
    await tester.tap(find.text('拒绝'));
    await tester.pumpAndSettle();
  });

  testWidgets('SynAckPulseDot toggles pulsing true->false->true repeatedly without Ticker error', (tester) async {
    Widget buildDot(bool pulsing) => MaterialApp(
          theme: SynAckTheme.light(),
          home: Scaffold(
            body: Center(
              child: SynAckPulseDot(color: Colors.green, pulsing: pulsing),
            ),
          ),
        );

    await tester.pumpWidget(buildDot(false));
    await tester.pump(const Duration(milliseconds: 50));
    await tester.pumpWidget(buildDot(true));
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pumpWidget(buildDot(false));
    await tester.pump(const Duration(milliseconds: 50));
    await tester.pumpWidget(buildDot(true));
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pumpWidget(buildDot(false));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
  });
}
