import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/resume_entry_form.dart';

Json certificationEntry() => {
  'id': 'certification-1',
  'revision': 'certification-r1',
  'name': 'Original certification',
  'issuer': 'Original issuer',
  'credentialId': 'CERT-123',
  'year': 2022,
  'month': 3,
  'expiryYear': null,
  'expiryMonth': null,
  'link': 'https://example.test/certification',
  'onResumes': false,
  'untouched': {'source': 'kept'},
};

Json publicationEntry() => {
  'id': 'publication-1',
  'revision': 'publication-r1',
  'citation': 'Journal citation\n\n  Indented line\nFinal line  ',
  'link': 'https://example.test/publication',
  'onResumes': true,
  'untouched': ['keep', 'these'],
};

Widget app({
  required Json entry,
  required bool certification,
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
                builder: (_) => ResumeEntryForm(
                  certification: certification,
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
    'certification Save returns a complete merged entry with nullable dates',
    (tester) async {
      final entry = certificationEntry();
      Json? returned;
      await tester.pumpWidget(
        app(
          entry: entry,
          certification: true,
          writable: true,
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.text('Certification'), findsOneWidget);
      for (final field in [
        'name',
        'issuer',
        'credentialId',
        'year',
        'month',
        'expiryYear',
        'expiryMonth',
        'link',
        'onResumes',
      ]) {
        expect(find.byKey(ValueKey('entry-$field')), findsOneWidget);
      }
      expect(
        tester
            .widget<FilledButton>(find.widgetWithText(FilledButton, 'Save'))
            .onPressed,
        isNull,
      );

      await enterField(tester, 'name', '  New certification  ');
      await enterField(tester, 'issuer', ' New issuer ');
      await enterField(tester, 'credentialId', '  ID-456  ');
      await enterField(tester, 'link', ' https://new.example.test ');
      await enterField(tester, 'year', '');
      await enterField(tester, 'month', '4');
      await enterField(tester, 'expiryYear', '2100');
      await enterField(tester, 'expiryMonth', '12');
      await tester.ensureVisible(find.byKey(const ValueKey('entry-onResumes')));
      await tester.tap(find.byKey(const ValueKey('entry-onResumes')));
      await tester.pump();
      await save(tester);

      expect(returned, {
        ...entry,
        'name': '  New certification  ',
        'issuer': ' New issuer ',
        'credentialId': '  ID-456  ',
        'link': ' https://new.example.test ',
        'year': null,
        'month': 4,
        'expiryYear': 2100,
        'expiryMonth': 12,
        'onResumes': true,
      });
    },
  );

  testWidgets('publication Save preserves citation formatting and metadata', (
    tester,
  ) async {
    final entry = publicationEntry();
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: entry,
        certification: false,
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    expect(find.text('Publication'), findsOneWidget);
    expect(find.byKey(const ValueKey('entry-citation')), findsOneWidget);
    expect(find.byKey(const ValueKey('entry-link')), findsOneWidget);
    expect(find.byKey(const ValueKey('entry-onResumes')), findsOneWidget);

    const citation =
        '  Authors\n\n  Journal name, 2026\nDOI: 10.1234/example  ';
    await enterField(tester, 'citation', citation);
    await enterField(tester, 'link', 'https://new.example.test/paper');
    await tester.ensureVisible(find.byKey(const ValueKey('entry-onResumes')));
    await tester.tap(find.byKey(const ValueKey('entry-onResumes')));
    await tester.pump();
    await save(tester);

    expect(returned, {
      ...entry,
      'citation': citation,
      'link': 'https://new.example.test/paper',
      'onResumes': false,
    });
  });

  testWidgets('read-only entry disables all fields and hides Save', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(
        entry: publicationEntry(),
        certification: false,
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

  testWidgets('certification fields and date ranges are validated', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(
        entry: certificationEntry(),
        certification: true,
        writable: true,
        onResult: (_) {},
      ),
    );
    await openForm(tester);

    await enterField(tester, 'name', List.filled(301, 'n').join());
    await enterField(tester, 'issuer', List.filled(201, 'i').join());
    await enterField(tester, 'credentialId', List.filled(201, 'c').join());
    await enterField(tester, 'link', List.filled(501, 'l').join());
    await enterField(tester, 'year', '1899');
    await enterField(tester, 'month', '13');
    await enterField(tester, 'expiryYear', '2101');
    await enterField(tester, 'expiryMonth', '0');
    await save(tester);

    expect(find.text('Maximum 300 characters'), findsOneWidget);
    expect(find.text('Maximum 200 characters'), findsNWidgets(2));
    expect(find.text('Maximum 500 characters'), findsOneWidget);
    expect(find.text('Use a value from 1900 to 2100.'), findsNWidgets(2));
    expect(find.text('Use a value from 1 to 12.'), findsNWidgets(2));
  });

  testWidgets('publication citation has a 3000 character limit', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(
        entry: publicationEntry(),
        certification: false,
        writable: true,
        onResult: (_) {},
      ),
    );
    await openForm(tester);

    await enterField(tester, 'citation', List.filled(3001, 'c').join());
    await save(tester);

    expect(find.text('Maximum 3000 characters'), findsOneWidget);
  });

  testWidgets('back navigation confirms before discarding local edits', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        entry: certificationEntry(),
        certification: true,
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);
    await enterField(tester, 'name', 'Edited certification');

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    expect(find.text('Discard changes?'), findsOneWidget);
    await tester.tap(find.text('Keep editing'));
    await tester.pumpAndSettle();
    expect(find.text('Certification'), findsOneWidget);

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    expect(returned, isNull);
  });
}
