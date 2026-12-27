import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'package:vitae_mobile/data/demo_data.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/main.dart';

class AppHarness {
  const AppHarness(this.controller, this.repository);

  final AppearanceController controller;
  final DemoRepository repository;
}

Future<AppHarness> pumpDossier(
  WidgetTester tester, {
  Size size = const Size(390, 844),
  bool reduceMotion = true,
  double textScale = 1,
  DossierThemeMode mode = DossierThemeMode.system,
}) async {
  await tester.binding.setSurfaceSize(size);
  addTearDown(() => tester.binding.setSurfaceSize(null));
  final controller = AppearanceController();
  await controller.update(
    AppearanceSettings(
      themeMode: mode,
      reduceMotion: reduceMotion,
      textScale: textScale,
    ),
    persist: false,
  );
  final repository = DemoRepository(now: DateTime(2026, 12, 16, 9));
  await tester.pumpWidget(
    DossierApp(controller: controller, repository: repository),
  );
  await tester.pumpAndSettle();
  return AppHarness(controller, repository);
}

Future<void> tapText(WidgetTester tester, String text) async {
  await tester.tap(find.text(text).first);
  await tester.pumpAndSettle();
}

Future<void> dragList(WidgetTester tester) async {
  for (var i = 0; i < 2; i += 1) {
    await tester.drag(find.byType(ListView).last, const Offset(0, -420));
    await tester.pumpAndSettle();
  }
}

Future<void> dragSheet(WidgetTester tester) async {
  await tester.drag(
    find.byType(SingleChildScrollView).last,
    const Offset(0, -260),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'short drag settles without a save; undo brings back the skipped card',
    (tester) async {
      final app = await pumpDossier(tester, reduceMotion: false);
      await tapText(tester, 'Find');
      final card = find.text('Fieldwork');
      final start = tester.getCenter(card);
      await tester.timedDrag(
        card,
        const Offset(54, 0),
        const Duration(milliseconds: 400),
      );
      await tester.pumpAndSettle();
      expect(tester.getCenter(card), start);
      expect(app.repository.savedJobs, isEmpty);
      await tapText(tester, 'Save job');
      expect(find.text('Berlin · Hybrid'), findsOneWidget);
      await tapText(tester, 'Skip');
      await tapText(tester, 'Undo');
      expect(find.text('Forma Studio'), findsOneWidget);
      expect(find.text('Fieldwork'), findsNothing);
    },
  );

  testWidgets('swipe travels after release and saves exactly once', (
    tester,
  ) async {
    final app = await pumpDossier(tester, reduceMotion: false);
    await tapText(tester, 'Find');
    final card = find.text('Fieldwork');
    final x = tester.getCenter(card).dx;
    await tester.drag(card, const Offset(115, 0));
    await tester.pump();
    final released = tester.getCenter(card).dx;
    expect(released, greaterThan(x));
    await tester.pump(const Duration(milliseconds: 80));
    expect(tester.getCenter(card).dx, greaterThan(released + 10));
    await tester.pumpAndSettle();
    expect(app.repository.savedJobs.single.id, 'fieldwork');
    expect(find.text('Forma Studio'), findsOneWidget);
  });

  testWidgets('saving every match finishes discovery', (tester) async {
    final app = await pumpDossier(tester, reduceMotion: false);
    await tapText(tester, 'Find');
    for (final _ in app.repository.visibleJobs) {
      await tapText(tester, 'Save job');
    }
    expect(find.text('You are all caught up'), findsOneWidget);
    await tapText(tester, 'Saved (3)');
    expect(find.text('Fieldwork'), findsOneWidget);
  });

  testWidgets('Match Deck saves and skips from buttons', (tester) async {
    final harness = await pumpDossier(tester);
    await tapText(tester, 'Find');
    expect(find.text('Find work'), findsOneWidget);

    await tapText(tester, 'Save job');
    expect(
      harness.repository.savedJobs.any((job) => job.id == 'fieldwork'),
      isTrue,
    );
    await tapText(tester, 'Skip');
    expect(
      harness.repository.visibleJobs.any((job) => job.id == 'forma'),
      isFalse,
    );
  });

  testWidgets('Docs offers pairing without importing demo records', (
    tester,
  ) async {
    FlutterSecureStorage.setMockInitialValues({});
    await pumpDossier(tester);
    await tapText(tester, 'Docs');
    await tester.tap(find.byTooltip('Open live Proof Room'));
    await tester.pumpAndSettle();
    expect(find.text('Connect to Vitae'), findsOneWidget);
    expect(find.text('Your documents'), findsNothing);
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(find.text('Your documents'), findsOneWidget);
  });

  testWidgets('Proof Room switches documents and applies a reversible edit', (
    tester,
  ) async {
    await pumpDossier(tester);
    await tapText(tester, 'Docs');
    expect(find.text('Your documents'), findsOneWidget);

    await tapText(tester, 'Cover letter');
    expect(find.textContaining('Tailored letter'), findsOneWidget);
    await dragList(tester);
    await tapText(tester, 'Refine draft');
    expect(find.text('Requested change'), findsOneWidget);
    await tapText(tester, 'Preview example edit');
    expect(find.textContaining('version 4'), findsOneWidget);
    await tapText(tester, 'Today');
    await tapText(tester, 'Docs');
    expect(find.textContaining('Tailored letter · version 4'), findsOneWidget);
    await tester.drag(find.byType(ListView).last, const Offset(0, 800));
    await tester.pumpAndSettle();
    await tapText(tester, 'Resume');
    expect(find.textContaining('Tailored resume · version 3'), findsOneWidget);
    await tapText(tester, 'Cover letter');
    await dragList(tester);
    expect(find.textContaining('Tailored letter · version 4'), findsOneWidget);
    await tapText(tester, 'Restore previous');
    expect(find.textContaining('version 3'), findsOneWidget);
  });

  testWidgets('Reply Desk opens a letter and saves a draft without sending', (
    tester,
  ) async {
    final harness = await pumpDossier(tester);
    await tester.tap(find.byTooltip('Inbox'));
    await tester.pumpAndSettle();
    expect(find.text('Inbox'), findsOneWidget);

    await tapText(tester, 'Portfolio interview');
    expect(find.text('Reply desk'), findsOneWidget);
    await dragList(tester);
    await tapText(tester, 'Draft reply');
    expect(find.text('Message'), findsOneWidget);
    await dragSheet(tester);
    await tapText(tester, 'Save draft');
    expect(
      harness.repository.threadById('northstar-mail')?.draft.isNotEmpty,
      isTrue,
    );
    expect(
      harness.repository.threadById('northstar-mail')?.demoConfirmed,
      isFalse,
    );
  });

  testWidgets('Settings previews dark mode and cancels cleanly', (
    tester,
  ) async {
    final harness = await pumpDossier(tester);
    await tester.tap(find.text('JD').last);
    await tester.pumpAndSettle();
    expect(find.text('Profile & settings'), findsOneWidget);

    await tapText(tester, 'Dark');
    expect(harness.controller.settings.themeMode, DossierThemeMode.dark);
    await tester.tap(find.byTooltip('Cancel changes'));
    await tester.pumpAndSettle();
    expect(harness.controller.settings.themeMode, DossierThemeMode.system);
  });

  testWidgets('Appearance preview applies the app text scale once', (
    tester,
  ) async {
    await pumpDossier(tester, textScale: 1.2);
    await tester.tap(find.text('JD').last);
    await tester.pumpAndSettle();
    await dragList(tester);
    final heading = find.text('Good evening, Jane');
    final scale = MediaQuery.of(tester.element(heading)).textScaler;
    expect(
      scale.scale(tester.widget<Text>(heading).style!.fontSize!),
      closeTo(28 * 1.2, 0.01),
    );
  });

  testWidgets('tablet rail reaches every destination', (tester) async {
    await pumpDossier(tester, size: const Size(1024, 768));
    expect(find.text('Profile & settings'), findsOneWidget);
    for (final label in <String>[
      'Track',
      'Find',
      'Docs',
      'Calendar',
      'Inbox',
      'Today',
    ]) {
      await tapText(tester, label);
      expect(tester.takeException(), isNull);
    }
  });

  for (final mode in [DossierThemeMode.light, DossierThemeMode.dark]) {
    for (final size in [const Size(320, 700), const Size(640, 360)]) {
      for (final scale in [1.0, 1.3]) {
        testWidgets('phone layouts at $scale text: $mode $size', (
          tester,
        ) async {
          await pumpDossier(tester, size: size, mode: mode, textScale: scale);
          expect(tester.takeException(), isNull, reason: 'Today');
          for (final label in <String>['Track', 'Find', 'Docs']) {
            await tapText(tester, label);
            expect(tester.takeException(), isNull, reason: label);
          }
          await tester.tap(find.byTooltip('Week ahead'));
          await tester.pumpAndSettle();
          expect(tester.takeException(), isNull);
          await tester.tap(find.byTooltip('Inbox'));
          await tester.pumpAndSettle();
          expect(tester.takeException(), isNull);
        });
      }
    }
  }
}
