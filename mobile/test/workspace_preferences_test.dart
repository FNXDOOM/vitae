import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/workspace_preferences.dart';

Widget panelApp(Widget child) => MaterialApp(home: Scaffold(body: child));

Future<void> reveal(WidgetTester tester, Finder finder) async {
  final list = find.byType(ListView).first;
  for (var attempt = 0; attempt < 8; attempt += 1) {
    final target = tester.getRect(finder);
    final viewport = tester.getRect(list);
    if (target.top >= viewport.top && target.bottom <= viewport.bottom) return;
    await tester.drag(
      list,
      Offset(0, target.bottom > viewport.bottom ? -360 : 360),
    );
    await tester.pumpAndSettle();
  }
}

Json preferences({
  String period = '30d',
  int days = 14,
  List<String> employers = const ['Example Ltd'],
  bool accepted = false,
  String note = 'Keep your next step small.',
  bool hidden = false,
}) => {
  'period': period,
  'days': days,
  'employers': employers,
  'accepted': accepted,
  'note': note,
  'hidden': hidden,
};

Json gaps() => {
  'items': [
    {'id': 'role-1', 'company': 'Northwind', 'role': 'Engineer'},
    {'id': 'role-2', 'company': '', 'role': 'Designer'},
  ],
};

void main() {
  testWidgets(
    'preferences emit period, days, employers, accept, and hide commands',
    (tester) async {
      final commands = <Json>[];
      await tester.binding.setSurfaceSize(const Size(320, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(
        panelApp(
          PreferencesPanel(
            data: preferences(),
            writable: true,
            destructive: false,
            submit: commands.add,
          ),
        ),
      );

      await tester.tap(find.byKey(const ValueKey('preferences-period')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('All time').last);
      await tester.pumpAndSettle();

      final days = find.byKey(const ValueKey('preferences-days'));
      await tester.ensureVisible(days);
      await tester.enterText(days, '45');
      await tester.pump();
      await tester.ensureVisible(
        find.byKey(const ValueKey('preferences-save-days')),
      );
      await tester.tap(find.byKey(const ValueKey('preferences-save-days')));

      final employers = find.byKey(const ValueKey('preferences-employers'));
      await tester.ensureVisible(employers);
      await tester.enterText(employers, 'Acme\nContoso');
      await tester.pump();
      await tester.ensureVisible(
        find.byKey(const ValueKey('preferences-save-employers')),
      );
      await tester.tap(
        find.byKey(const ValueKey('preferences-save-employers')),
      );

      final notice = find.textContaining(
        'The Bundesagentur für Arbeit has no official API.',
      );
      await reveal(tester, notice);
      expect(notice, findsOneWidget);
      final accept = find.byKey(const ValueKey('preferences-accept'));
      await reveal(tester, accept);
      await tester.tap(accept);

      final hide = find.byKey(const ValueKey('preferences-hide-note'));
      await reveal(tester, hide);
      await tester.tap(hide);
      await tester.pump();

      expect(commands, [
        {'action': 'PERIOD', 'period': 'all'},
        {'action': 'DAYS', 'days': 45},
        {'action': 'EMPLOYERS', 'text': 'Acme\nContoso'},
        {'action': 'ACCEPT', 'confirm': true},
        {'action': 'HIDE'},
      ]);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'preferences enforce the day range and respect read-only access',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        panelApp(
          PreferencesPanel(
            data: preferences(days: 61),
            writable: false,
            destructive: true,
            submit: commands.add,
          ),
        ),
      );

      expect(find.textContaining('Read-only access.'), findsOneWidget);
      expect(
        tester
            .widget<DropdownButtonFormField<String>>(
              find.byKey(const ValueKey('preferences-period')),
            )
            .onChanged,
        isNull,
      );
      expect(
        tester
            .widget<TextFormField>(
              find.byKey(const ValueKey('preferences-days')),
            )
            .enabled,
        isFalse,
      );
      expect(
        tester
            .widget<TextFormField>(
              find.byKey(const ValueKey('preferences-employers')),
            )
            .enabled,
        isFalse,
      );
      expect(
        tester
            .widget<CheckboxListTile>(
              find.byKey(const ValueKey('preferences-accept')),
            )
            .onChanged,
        isNull,
      );
      expect(
        tester
            .widget<FilledButton>(
              find.byKey(const ValueKey('preferences-save-days')),
            )
            .onPressed,
        isNull,
      );
      expect(
        tester
            .widget<TextButton>(
              find.byKey(const ValueKey('preferences-hide-note')),
            )
            .onPressed,
        isNull,
      );
      expect(
        find.textContaining('Enter a number from 1 to 60.'),
        findsOneWidget,
      );
      expect(commands, isEmpty);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets(
    'gap skills send selected role evidence or empty unlinked fields',
    (tester) async {
      final commands = <Json>[];
      await tester.binding.setSurfaceSize(const Size(320, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(
        panelApp(
          GapPanel(
            data: gaps(),
            writable: true,
            destructive: false,
            submit: commands.add,
          ),
        ),
      );

      final name = find.byKey(const ValueKey('gap-skill-name'));
      await tester.enterText(name, '  Payment systems  ');
      await tester.pump();
      final role = find.byKey(const ValueKey('gap-skill-role'));
      await tester.tap(role);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Northwind · Engineer').last);
      await tester.pumpAndSettle();
      final evidence = find.byKey(const ValueKey('gap-skill-evidence'));
      await tester.enterText(evidence, '  Designed the payout flow.  ');
      await tester.pump();
      final add = find.byKey(const ValueKey('gap-skill-add'));
      await tester.ensureVisible(add);
      await tester.tap(add);

      await tester.tap(role);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Profile only').last);
      await tester.pumpAndSettle();
      await tester.ensureVisible(add);
      await tester.tap(add);

      expect(commands, [
        {
          'action': 'ADD',
          'name': 'Payment systems',
          'roleId': 'role-1',
          'evidence': 'Designed the payout flow.',
        },
        {
          'action': 'ADD',
          'name': 'Payment systems',
          'roleId': '',
          'evidence': '',
        },
      ]);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('gap panel disables all changes in read-only mode', (
    tester,
  ) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      panelApp(
        GapPanel(
          data: gaps(),
          writable: false,
          destructive: false,
          submit: commands.add,
        ),
      ),
    );

    expect(find.textContaining('Read-only access.'), findsOneWidget);
    expect(
      tester
          .widget<TextFormField>(find.byKey(const ValueKey('gap-skill-name')))
          .enabled,
      isFalse,
    );
    expect(
      tester
          .widget<DropdownButtonFormField<String>>(
            find.byKey(const ValueKey('gap-skill-role')),
          )
          .onChanged,
      isNull,
    );
    expect(
      tester
          .widget<FilledButton>(find.byKey(const ValueKey('gap-skill-add')))
          .onPressed,
      isNull,
    );
    expect(commands, isEmpty);
    expect(tester.takeException(), isNull);
  });
}
