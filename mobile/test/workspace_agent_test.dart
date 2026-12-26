import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/workspace_agent.dart';

Json settings({
  bool enabled = false,
  int hour = 8,
  String covers = 'half',
  int maxScores = 15,
  int maxDrafts = 2,
  bool autoDraft = false,
}) => {
  'enabled': enabled,
  'hour': hour,
  'covers': covers,
  'maxScores': maxScores,
  'maxDrafts': maxDrafts,
  'autoDraft': autoDraft,
};

Json savedSearch({bool enabled = false}) => {
  'id': 'search-1',
  'name': 'Design roles',
  'enabled': enabled,
  'profileId': 'profile-1',
  'query': {
    'keywords': 'Product designer',
    'place': 'Berlin',
    'country': 'de',
    'radiusKm': 25,
    'remoteOnly': false,
    'postedWithin': 'week',
    'experience': 'senior',
    'experienceTo': 'lead',
    'payMin': 80000,
    'payReach': true,
    'payNeedsSalary': true,
    'payNeedsCurrency': true,
    'legacyFilter': {'preserve': true},
  },
};

Json agentData({
  Json? agentSettings,
  List<Json>? items,
  String? profileId = 'profile-1',
}) => {
  'settings': agentSettings ?? settings(),
  'items': items ?? [savedSearch()],
  'profiles': <Json>[
    {'id': 'profile-1', 'name': 'Main profile'},
    {'id': 'profile-2', 'name': 'Second profile'},
  ],
  'profileId': profileId,
};

Widget app({
  required Json data,
  required bool writable,
  bool destructive = false,
  required ValueChanged<Json> onCommand,
}) => MaterialApp(
  home: Scaffold(
    body: AgentPanel(
      data: data,
      writable: writable,
      destructive: destructive,
      submit: onCommand,
    ),
  ),
);

Future<void> chooseDropdown(WidgetTester tester, Key key, String option) async {
  final field = find.byKey(key);
  await tester.ensureVisible(field);
  await tester.tap(field);
  await tester.pumpAndSettle();
  await tester.tap(find.text(option).last);
  await tester.pumpAndSettle();
}

Future<void> reveal(WidgetTester tester, Finder finder) async {
  final list = find.byType(ListView).first;
  for (
    var attempt = 0;
    attempt < 10 && finder.hitTestable().evaluate().isEmpty;
    attempt += 1
  ) {
    await tester.drag(list, const Offset(0, -360));
    await tester.pumpAndSettle();
  }
}

void main() {
  testWidgets(
    'new searches inherit profile levels and city, leaving existing queries intact',
    (tester) async {
      final data = agentData(items: []);
      data['profiles'][0]['defaults'] = {
        'place': 'Berlin',
        'country': 'Germany',
        'experience': 'senior',
        'radiusKm': 50,
        'remoteOnly': false,
      };
      await tester.pumpWidget(
        app(data: data, writable: true, onCommand: (_) {}),
      );
      final add = find.byKey(const ValueKey('agent-add-search'));
      await reveal(tester, add);
      await tester.tap(add);
      await tester.pumpAndSettle();
      await reveal(tester, find.byKey(const ValueKey('agent-search-place')));
      expect(find.text('Berlin'), findsOneWidget);
      expect(find.text('Germany'), findsWidgets);
      expect(find.text('50 km'), findsWidgets);
    },
  );
  testWidgets(
    'search edits save a complete query and preserve untouched fields',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        app(data: agentData(), writable: true, onCommand: commands.add),
      );

      final edit = find.byKey(const ValueKey('agent-edit-search-1'));
      await reveal(tester, edit);
      await tester.tap(edit);
      await tester.pumpAndSettle();
      final keywords = find.byKey(const ValueKey('agent-search-keywords'));
      await reveal(tester, keywords);
      await tester.enterText(keywords, 'Research lead');
      final save = find.byKey(const ValueKey('agent-save-search'));
      await reveal(tester, save);
      await tester.tap(save);
      await tester.pumpAndSettle();

      final originalQuery = savedSearch()['query'] as Json;
      expect(commands, [
        {
          'action': 'SAVE',
          'id': 'search-1',
          'name': 'Design roles',
          'profileId': 'profile-1',
          'enabled': false,
          'query': {...originalQuery, 'keywords': 'Research lead'},
        },
      ]);
    },
  );

  testWidgets(
    'settings changes wait for Save and include only changed values',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        app(data: agentData(), writable: true, onCommand: commands.add),
      );

      await chooseDropdown(
        tester,
        const ValueKey('agent-setting-hour'),
        '12:00',
      );
      expect(commands, isEmpty);

      final save = find.byKey(const ValueKey('agent-save-settings'));
      await tester.ensureVisible(save);
      await tester.tap(save);
      await tester.pumpAndSettle();
      expect(commands, [
        {
          'action': 'SETTINGS',
          'changes': {'hour': 12},
        },
      ]);
    },
  );

  testWidgets(
    'automatic drafts show a warning and wait for an explicit settings save',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        app(data: agentData(), writable: true, onCommand: commands.add),
      );

      final autoDraft = find.byKey(const ValueKey('agent-setting-auto-draft'));
      await reveal(tester, autoDraft);
      await tester.tap(autoDraft);
      await tester.pumpAndSettle();
      expect(find.text('Prepare drafts automatically?'), findsOneWidget);
      expect(find.textContaining('may incur provider charges'), findsOneWidget);
      await tester.tap(find.text('Prepare drafts'));
      await tester.pumpAndSettle();
      expect(commands, isEmpty);

      final save = find.byKey(const ValueKey('agent-save-settings'));
      await reveal(tester, save);
      await tester.tap(save);
      await tester.pumpAndSettle();
      expect(commands, [
        {
          'action': 'SETTINGS',
          'changes': {'autoDraft': true},
        },
      ]);
    },
  );

  testWidgets('enabling automatic search warns, and deletion is confirmed', (
    tester,
  ) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      app(
        data: agentData(),
        writable: true,
        destructive: true,
        onCommand: commands.add,
      ),
    );

    final toggle = find.byKey(const ValueKey('agent-search-toggle-search-1'));
    await reveal(tester, toggle);
    await tester.tap(toggle);
    await tester.pumpAndSettle();
    expect(find.text('Enable automatic search?'), findsOneWidget);
    expect(
      find.textContaining('Nothing will be applied or sent.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Enable search'));
    await tester.pumpAndSettle();
    expect(commands, [
      {'action': 'ENABLE', 'id': 'search-1', 'enabled': true},
    ]);

    final delete = find.byKey(const ValueKey('agent-delete-search-1'));
    await reveal(tester, delete);
    await tester.tap(delete);
    await tester.pumpAndSettle();
    expect(find.textContaining('This cannot be undone.'), findsOneWidget);
    await tester.tap(find.text('Delete search'));
    await tester.pumpAndSettle();
    expect(commands.last, {
      'action': 'DELETE',
      'id': 'search-1',
      'confirm': true,
    });
  });

  testWidgets('read-only and dependent controls are disabled', (tester) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      app(
        data: agentData(),
        writable: false,
        destructive: true,
        onCommand: commands.add,
      ),
    );

    expect(
      find.text('Read-only access. Changes are disabled on this device.'),
      findsOneWidget,
    );
    expect(
      tester
          .widget<SwitchListTile>(
            find.byKey(const ValueKey('agent-setting-enabled')),
          )
          .onChanged,
      isNull,
    );
    expect(
      tester
          .widget<DropdownButtonFormField<int>>(
            find.byKey(const ValueKey('agent-setting-hour')),
          )
          .onChanged,
      isNull,
    );
    expect(
      tester
          .widget<DropdownButtonFormField<int>>(
            find.byKey(const ValueKey('agent-setting-max-drafts')),
          )
          .onChanged,
      isNull,
    );
    expect(
      tester
          .widget<SwitchListTile>(
            find.byKey(const ValueKey('agent-search-toggle-search-1')),
          )
          .onChanged,
      isNull,
    );
    expect(
      tester
          .widget<OutlinedButton>(
            find.byKey(const ValueKey('agent-edit-search-1')),
          )
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<TextButton>(
            find.byKey(const ValueKey('agent-delete-search-1')),
          )
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<OutlinedButton>(
            find.byKey(const ValueKey('agent-add-search')),
          )
          .onPressed,
      isNull,
    );
    expect(commands, isEmpty);
  });

  testWidgets('draft limit stays disabled unless automatic drafting is on', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(data: agentData(), writable: true, onCommand: (_) {}),
    );

    expect(
      tester
          .widget<DropdownButtonFormField<int>>(
            find.byKey(const ValueKey('agent-setting-max-drafts')),
          )
          .onChanged,
      isNull,
    );
  });

  testWidgets('layout remains usable on a narrow phone', (tester) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(320, 720);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    await tester.pumpWidget(
      app(data: agentData(), writable: true, onCommand: (_) {}),
    );
    await tester.pumpAndSettle();

    expect(find.text('Recurring searches (1/3)'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
