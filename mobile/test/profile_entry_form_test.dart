import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_entry_form.dart';

Json projectEntry() => {
  'id': 'project-1',
  'revision': 'project-r1',
  'name': 'Original project',
  'link': 'https://example.test',
  'bullets': 'First line\nSecond line',
  'startYear': 2020,
  'startMonth': 3,
  'endYear': null,
  'endMonth': null,
  'current': false,
  'skillIds': ['skill-1', 'skill-2'],
  'untouched': {'source': 'kept'},
};

Json educationEntry() => {
  'id': 'education-1',
  'revision': 'education-r1',
  'degree': 'Bachelor',
  'school': 'Example University',
  'notes': 'Original notes\n',
  'startYear': 2001,
  'startMonth': 9,
  'endYear': 2005,
  'endMonth': 6,
  'current': false,
  'untouched': ['keep', 'these'],
};

Widget app({
  required Json entry,
  required bool project,
  required bool writable,
  required ValueChanged<Json?> onResult,
}) => MaterialApp(
  home: Builder(
    builder: (context) => Scaffold(
      body: Center(
        child: TextButton(
          onPressed: () async {
            final result = await Navigator.of(context).push<Json>(
              MaterialPageRoute<Json>(
                builder: (_) => ProfileEntryForm(
                  project: project,
                  entry: entry,
                  writable: writable,
                ),
              ),
            );
            onResult(result);
          },
          child: const Text('Open'),
        ),
      ),
    ),
  ),
);

Future<void> openForm(WidgetTester tester) async {
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
}

Future<void> enterField(WidgetTester tester, String field, String value) async {
  final finder = find.byKey(ValueKey('entry-$field'));
  await tester.ensureVisible(finder);
  await tester.enterText(finder, value);
  await tester.pump();
}

Future<void> save(WidgetTester tester) async {
  final finder = find.text('Save');
  await tester.ensureVisible(finder);
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'project Save returns a complete merged row with nullable dates',
    (tester) async {
      final entry = projectEntry();
      Json? returned;
      await tester.pumpWidget(
        app(
          entry: entry,
          project: true,
          writable: true,
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.text('Project'), findsOneWidget);
      expect(find.byKey(const ValueKey('entry-name')), findsOneWidget);
      expect(find.byKey(const ValueKey('entry-link')), findsOneWidget);
      expect(find.byKey(const ValueKey('entry-bullets')), findsOneWidget);
      expect(
        tester
            .widget<FilledButton>(find.widgetWithText(FilledButton, 'Save'))
            .onPressed,
        isNull,
      );

      await enterField(tester, 'name', '  New project  ');
      await enterField(tester, 'link', ' https://new.example.test ');
      await enterField(tester, 'bullets', ' Updated line \nSecond line  ');
      await enterField(tester, 'startYear', '');
      await enterField(tester, 'startMonth', '4');
      await enterField(tester, 'endYear', '2100');
      await tester.ensureVisible(find.byType(SwitchListTile));
      await tester.tap(find.byType(SwitchListTile));
      await tester.pump();

      expect(
        tester
            .widget<FilledButton>(find.widgetWithText(FilledButton, 'Save'))
            .onPressed,
        isNotNull,
      );
      await save(tester);

      expect(returned, {
        ...entry,
        'name': '  New project  ',
        'link': ' https://new.example.test ',
        'bullets': ' Updated line \nSecond line  ',
        'startYear': null,
        'startMonth': 4,
        'endYear': 2100,
        'endMonth': null,
        'current': true,
      });
    },
  );

  testWidgets('education Save preserves metadata and edited text whitespace', (
    tester,
  ) async {
    final entry = educationEntry();
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: entry,
        project: false,
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    expect(find.text('Education'), findsOneWidget);
    expect(find.byKey(const ValueKey('entry-degree')), findsOneWidget);
    expect(find.byKey(const ValueKey('entry-school')), findsOneWidget);
    expect(find.byKey(const ValueKey('entry-notes')), findsOneWidget);

    await enterField(tester, 'degree', '  Master  ');
    await enterField(tester, 'school', ' New School ');
    await enterField(tester, 'notes', ' Note one \nNote two  ');
    await enterField(tester, 'startYear', '');
    await enterField(tester, 'startMonth', '2');
    await enterField(tester, 'endYear', '2024');
    await enterField(tester, 'endMonth', '12');
    await save(tester);

    expect(returned, {
      ...entry,
      'degree': '  Master  ',
      'school': ' New School ',
      'notes': ' Note one \nNote two  ',
      'startYear': null,
      'startMonth': 2,
      'endYear': 2024,
      'endMonth': 12,
    });
  });

  testWidgets('read-only entry hides Save and disables every control', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(
        entry: projectEntry(),
        project: true,
        writable: false,
        onResult: (_) {},
      ),
    );
    await openForm(tester);

    expect(find.text('Save'), findsNothing);
    expect(
      tester
          .widgetList<TextField>(find.byType(TextField))
          .every((field) => field.readOnly),
      isTrue,
    );
    expect(
      tester.widget<SwitchListTile>(find.byType(SwitchListTile)).onChanged,
      isNull,
    );
  });

  testWidgets('date ranges and both project character limits are validated', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: projectEntry(),
        project: true,
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    await enterField(tester, 'name', List.filled(201, 'n').join());
    await enterField(tester, 'link', List.filled(501, 'l').join());
    await enterField(tester, 'bullets', List.filled(10001, 'b').join());
    await enterField(tester, 'startYear', '1899');
    await enterField(tester, 'startMonth', '13');
    await enterField(tester, 'endYear', '2101');
    await enterField(tester, 'endMonth', '0');
    await save(tester);

    expect(find.text('Maximum 200 characters'), findsOneWidget);
    expect(find.text('Maximum 500 characters'), findsOneWidget);
    expect(find.text('Maximum 10000 characters'), findsOneWidget);
    expect(find.text('Use a value from 1900 to 2100.'), findsNWidgets(2));
    expect(find.text('Use a value from 1 to 12.'), findsNWidgets(2));
    expect(returned, isNull);
  });

  testWidgets('education character limits are validated', (tester) async {
    await tester.pumpWidget(
      app(
        entry: educationEntry(),
        project: false,
        writable: true,
        onResult: (_) {},
      ),
    );
    await openForm(tester);

    await enterField(tester, 'degree', List.filled(201, 'd').join());
    await enterField(tester, 'school', List.filled(201, 's').join());
    await enterField(tester, 'notes', List.filled(5001, 'n').join());
    await save(tester);

    expect(find.text('Maximum 200 characters'), findsNWidgets(2));
    expect(find.text('Maximum 5000 characters'), findsOneWidget);
  });

  testWidgets('back navigation asks before discarding local edits', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: educationEntry(),
        project: false,
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);
    await enterField(tester, 'degree', 'Edited degree');

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    expect(find.text('Discard changes?'), findsOneWidget);
    await tester.tap(find.text('Keep editing'));
    await tester.pumpAndSettle();
    expect(find.text('Education'), findsOneWidget);

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    expect(returned, isNull);
  });
}
