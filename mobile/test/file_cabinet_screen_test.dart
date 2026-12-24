import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:vitae_mobile/data/demo_data.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/features/file_cabinet_screen.dart';

void main() {
  testWidgets('live draft exposes the stage menu for first send', (
    tester,
  ) async {
    final controller = AppearanceController();
    final settings = controller.settings;
    const palette = DossierPalette.light();
    const application = ApplicationItem(
      id: 'app_draft',
      company: 'Acme',
      role: 'Designer',
      stage: DossierStage.draft,
      revision: '2026-12-19T12:00:00Z',
    );
    DossierStage? movedTo;

    await tester.pumpWidget(
      MaterialApp(
        theme: buildDossierTheme(palette, settings),
        builder: (context, child) => DossierScope(
          palette: palette,
          settings: settings,
          controller: controller,
          child: child ?? const SizedBox.shrink(),
        ),
        home: Scaffold(
          body: FileCabinetScreen.live(
            liveItems: const [application],
            profileName: 'Ada',
            onNewApplication: null,
            onOpen: null,
            onMove: (item, stage) => movedTo = stage,
          ),
        ),
      ),
    );
    await tester.tap(find.text('List'));
    await tester.pumpAndSettle();

    final menu = find.byTooltip('Change stage for Acme');
    expect(menu, findsOneWidget);
    await tester.tap(menu);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Sent').last);
    await tester.pumpAndSettle();

    expect(movedTo, DossierStage.sent);
  });
}
