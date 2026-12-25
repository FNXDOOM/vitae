import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/reference_form.dart';

Json referenceEntry() => {
  'id': 'reference-1',
  'revision': 'reference-r1',
  'name': 'Original name',
  'relation': 'Former manager',
  'company': 'Original company',
  'email': 'original@example.test',
  'phone': '+1 555 010 0001',
  'untouched': {'source': 'kept'},
};

Widget app({
  required Json entry,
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
                builder: (_) => ReferenceForm(entry: entry, writable: writable),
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
  final finder = find.byKey(ValueKey('reference-$field'));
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
    'Save returns merged reference strings without trimming or format checks',
    (tester) async {
      final entry = referenceEntry();
      Json? returned;
      await tester.pumpWidget(
        app(
          entry: entry,
          writable: true,
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.text('Reference'), findsOneWidget);
      for (final field in ['name', 'relation', 'company', 'email', 'phone']) {
        expect(find.byKey(ValueKey('reference-$field')), findsOneWidget);
      }
      expect(
        tester
            .widget<FilledButton>(find.widgetWithText(FilledButton, 'Save'))
            .onPressed,
        isNull,
      );

      await enterField(tester, 'name', '  New name  ');
      await enterField(tester, 'relation', '');
      await enterField(tester, 'company', ' New company ');
      await enterField(tester, 'email', 'not an email address');
      await enterField(tester, 'phone', 'phone ext. ???');
      await save(tester);

      expect(returned, {
        ...entry,
        'name': '  New name  ',
        'relation': '',
        'company': ' New company ',
        'email': 'not an email address',
        'phone': 'phone ext. ???',
      });
    },
  );

  testWidgets('every reference field accepts an empty string', (tester) async {
    final entry = referenceEntry();
    Json? returned;
    await tester.pumpWidget(
      app(entry: entry, writable: true, onResult: (value) => returned = value),
    );
    await openForm(tester);

    for (final field in ['name', 'relation', 'company', 'email', 'phone']) {
      await enterField(tester, field, '');
    }
    await save(tester);

    expect(returned, {
      ...entry,
      'name': '',
      'relation': '',
      'company': '',
      'email': '',
      'phone': '',
    });
  });

  testWidgets('read-only copy preview disables fields and hides Save', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(entry: referenceEntry(), writable: false, onResult: (_) {}),
    );
    await openForm(tester);

    expect(find.text('Save'), findsNothing);
    expect(
      tester
          .widgetList<TextField>(find.byType(TextField))
          .every((field) => field.readOnly),
      isTrue,
    );
  });

  testWidgets('all five character limits are validated', (tester) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: referenceEntry(),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    await enterField(tester, 'name', List.filled(201, 'n').join());
    await enterField(tester, 'relation', List.filled(201, 'r').join());
    await enterField(tester, 'company', List.filled(201, 'c').join());
    await enterField(tester, 'email', List.filled(321, 'e').join());
    await enterField(tester, 'phone', List.filled(61, 'p').join());
    await save(tester);

    expect(find.text('Maximum 200 characters'), findsNWidgets(3));
    expect(find.text('Maximum 320 characters'), findsOneWidget);
    expect(find.text('Maximum 60 characters'), findsOneWidget);
    expect(returned, isNull);
  });

  testWidgets('back navigation confirms before discarding local edits', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: referenceEntry(),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);
    await enterField(tester, 'name', 'Edited reference');

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    expect(find.text('Discard changes?'), findsOneWidget);
    await tester.tap(find.text('Keep editing'));
    await tester.pumpAndSettle();
    expect(find.text('Reference'), findsOneWidget);

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    expect(returned, isNull);
  });
}
