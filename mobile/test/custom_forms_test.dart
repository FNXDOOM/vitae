import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/custom_forms.dart';

Json customSection() => {
  'id': 'section-1',
  'title': 'Awards',
  'format': 'LINES',
  'countsAs': 'EXTRA_ACTIVITIES',
  'items': [
    {'id': 'item-1', 'title': 'Best paper'},
  ],
  'untouched': {'source': 'kept'},
};

Json customItem() => {
  'id': 'item-1',
  'revision': 'item-r1',
  'sectionId': 'section-1',
  'title': 'Original title',
  'subtitle': 'Original subtitle',
  'startYear': 2020,
  'startMonth': 3,
  'endYear': 2022,
  'endMonth': 4,
  'current': false,
  'details': 'Original details',
  'link': 'https://example.test',
  'onResumes': false,
  'untouched': {'source': 'kept'},
};

Widget app({
  required WidgetBuilder buildForm,
  required ValueChanged<Json?> onResult,
}) => MaterialApp(
  home: Builder(
    builder: (context) => Scaffold(
      body: Center(
        child: TextButton(
          onPressed: () async {
            final result = await Navigator.of(
              context,
            ).push<Json>(MaterialPageRoute<Json>(builder: buildForm));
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
  final finder = find.byKey(ValueKey('custom-$field'));
  await tester.ensureVisible(finder);
  await tester.enterText(finder, value);
  await tester.pump();
}

Future<void> selectOption(
  WidgetTester tester,
  String field,
  String option,
) async {
  final finder = find.byKey(ValueKey('custom-$field'));
  await tester.ensureVisible(finder);
  await tester.tap(finder);
  await tester.pumpAndSettle();
  await tester.tap(find.text(option).last);
  await tester.pumpAndSettle();
}

Future<void> save(WidgetTester tester) async {
  final finder = find.text('Save');
  await tester.ensureVisible(finder);
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

void main() {
  group('CustomSectionForm', () {
    testWidgets('create returns only trimmed section fields', (tester) async {
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              const CustomSectionForm(section: null, writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.text('New section'), findsOneWidget);
      expect(find.byKey(const ValueKey('custom-title')), findsOneWidget);
      expect(find.byKey(const ValueKey('custom-format')), findsOneWidget);
      expect(find.byKey(const ValueKey('custom-countsAs')), findsOneWidget);
      expect(
        tester
            .widget<DropdownButtonFormField<String>>(
              find.byKey(const ValueKey('custom-format')),
            )
            .initialValue,
        'ENTRIES',
      );
      expect(
        tester
            .widget<DropdownButtonFormField<String>>(
              find.byKey(const ValueKey('custom-countsAs')),
            )
            .initialValue,
        'EXTRA_ACTIVITIES',
      );

      await enterField(tester, 'title', '  Community work  ');
      await selectOption(tester, 'format', 'Lines');
      await selectOption(tester, 'countsAs', 'Education');
      await save(tester);

      expect(returned, {
        'title': 'Community work',
        'format': 'LINES',
        'countsAs': 'EDUCATION',
      });
    });

    testWidgets('existing format is fixed and result contains no metadata', (
      tester,
    ) async {
      final section = customSection();
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) => CustomSectionForm(section: section, writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.text('Lines'), findsOneWidget);
      expect(
        find.text(
          'Change the format in the web app. Switching formats updates drafts.',
        ),
        findsOneWidget,
      );
      expect(find.byType(DropdownButtonFormField<String>), findsOneWidget);
      expect(
        tester
            .widget<DropdownButtonFormField<String>>(
              find.byKey(const ValueKey('custom-countsAs')),
            )
            .initialValue,
        'EXTRA_ACTIVITIES',
      );

      await enterField(tester, 'title', '  Talks and awards ');
      await selectOption(tester, 'countsAs', 'Work experience');
      await save(tester);

      expect(returned, {
        'title': 'Talks and awards',
        'format': 'LINES',
        'countsAs': 'WORK_EXPERIENCE',
      });
      expect(returned!.keys, {'title', 'format', 'countsAs'});
    });

    testWidgets('section title is required and limited after trimming', (
      tester,
    ) async {
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              const CustomSectionForm(section: null, writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      await enterField(tester, 'title', '   ');
      await save(tester);
      expect(find.text('Enter a section name.'), findsOneWidget);

      await enterField(tester, 'title', List.filled(101, 'x').join());
      await save(tester);
      expect(find.text('Maximum 100 characters'), findsOneWidget);

      final boundaryTitle = List.filled(100, 'x').join();
      await enterField(tester, 'title', '  $boundaryTitle  ');
      await save(tester);
      expect(returned?['title'], boundaryTitle);
    });

    testWidgets('read-only section disables controls and hides Save', (
      tester,
    ) async {
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              CustomSectionForm(section: customSection(), writable: false),
          onResult: (_) {},
        ),
      );
      await openForm(tester);

      expect(find.text('Save'), findsNothing);
      expect(
        tester
            .widget<TextField>(
              find.descendant(
                of: find.byKey(const ValueKey('custom-title')),
                matching: find.byType(TextField),
              ),
            )
            .readOnly,
        isTrue,
      );
      expect(
        tester
            .widget<DropdownButtonFormField<String>>(
              find.byKey(const ValueKey('custom-countsAs')),
            )
            .onChanged,
        isNull,
      );
      expect(find.text('Lines'), findsOneWidget);
    });

    testWidgets('back navigation confirms before discarding edits', (
      tester,
    ) async {
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              CustomSectionForm(section: customSection(), writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);
      await enterField(tester, 'title', 'Edited section');

      await tester.tap(find.byType(BackButton));
      await tester.pumpAndSettle();
      expect(find.text('Discard changes?'), findsOneWidget);
      await tester.tap(find.text('Keep editing'));
      await tester.pumpAndSettle();
      expect(find.text('Custom section'), findsOneWidget);

      await tester.tap(find.byType(BackButton));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Discard'));
      await tester.pumpAndSettle();
      expect(returned, isNull);
    });
  });

  group('CustomItemForm', () {
    testWidgets('entries Save returns a merged item with nullable dates', (
      tester,
    ) async {
      final item = customItem();
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              CustomItemForm(item: item, format: 'ENTRIES', writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      for (final field in [
        'title',
        'subtitle',
        'startYear',
        'startMonth',
        'endYear',
        'endMonth',
        'details',
        'link',
        'current',
        'onResumes',
      ]) {
        expect(find.byKey(ValueKey('custom-$field')), findsOneWidget);
      }

      await enterField(tester, 'title', 'New title');
      await enterField(tester, 'subtitle', 'New place');
      await enterField(tester, 'startYear', '');
      await enterField(tester, 'startMonth', '2');
      await enterField(tester, 'endYear', '2100');
      await enterField(tester, 'endMonth', '');
      await enterField(tester, 'details', 'Updated details\nSecond line');
      await enterField(tester, 'link', 'https://new.example.test');
      await tester.ensureVisible(find.byKey(const ValueKey('custom-current')));
      await tester.tap(find.byKey(const ValueKey('custom-current')));
      await tester.pump();
      await tester.ensureVisible(
        find.byKey(const ValueKey('custom-onResumes')),
      );
      await tester.tap(find.byKey(const ValueKey('custom-onResumes')));
      await tester.pump();
      await save(tester);

      expect(returned, {
        ...item,
        'title': 'New title',
        'subtitle': 'New place',
        'startYear': null,
        'startMonth': 2,
        'endYear': 2100,
        'endMonth': null,
        'details': 'Updated details\nSecond line',
        'link': 'https://new.example.test',
        'current': true,
        'onResumes': true,
      });
    });

    testWidgets('lines show multiline text and preserve hidden fields', (
      tester,
    ) async {
      final item = customItem();
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              CustomItemForm(item: item, format: 'LINES', writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.byKey(const ValueKey('custom-title')), findsOneWidget);
      expect(find.byKey(const ValueKey('custom-link')), findsOneWidget);
      expect(find.byKey(const ValueKey('custom-subtitle')), findsNothing);
      expect(find.byKey(const ValueKey('custom-startYear')), findsNothing);
      expect(
        tester
            .widget<TextField>(
              find.descendant(
                of: find.byKey(const ValueKey('custom-title')),
                matching: find.byType(TextField),
              ),
            )
            .maxLines,
        isNull,
      );

      const text = '  Best Paper Award\nCHI 2026  ';
      await enterField(tester, 'title', text);
      await enterField(tester, 'link', 'https://new.example.test/paper');
      await tester.ensureVisible(
        find.byKey(const ValueKey('custom-onResumes')),
      );
      await tester.tap(find.byKey(const ValueKey('custom-onResumes')));
      await tester.pump();
      await save(tester);

      expect(returned, {
        ...item,
        'title': text,
        'link': 'https://new.example.test/paper',
        'onResumes': true,
      });
    });

    testWidgets('inline shows only item title and resumes switch', (
      tester,
    ) async {
      final item = customItem();
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) =>
              CustomItemForm(item: item, format: 'INLINE', writable: true),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      expect(find.byKey(const ValueKey('custom-title')), findsOneWidget);
      expect(find.byKey(const ValueKey('custom-link')), findsNothing);
      expect(find.byKey(const ValueKey('custom-details')), findsNothing);
      expect(find.byKey(const ValueKey('custom-current')), findsNothing);
      expect(find.byKey(const ValueKey('custom-onResumes')), findsOneWidget);

      await enterField(tester, 'title', 'Climbing');
      await save(tester);
      expect(returned, {...item, 'title': 'Climbing'});
    });

    testWidgets('entry fields and date ranges are validated', (tester) async {
      await tester.pumpWidget(
        app(
          buildForm: (_) => CustomItemForm(
            item: customItem(),
            format: 'ENTRIES',
            writable: true,
          ),
          onResult: (_) {},
        ),
      );
      await openForm(tester);

      await enterField(tester, 'title', List.filled(3001, 't').join());
      await enterField(tester, 'subtitle', List.filled(301, 's').join());
      await enterField(tester, 'details', List.filled(10001, 'd').join());
      await enterField(tester, 'link', List.filled(501, 'l').join());
      await enterField(tester, 'startYear', '1899');
      await enterField(tester, 'startMonth', '13');
      await enterField(tester, 'endYear', '2101');
      await enterField(tester, 'endMonth', '0');
      await save(tester);

      expect(find.text('Maximum 3000 characters'), findsOneWidget);
      expect(find.text('Maximum 300 characters'), findsOneWidget);
      expect(find.text('Maximum 10000 characters'), findsOneWidget);
      expect(find.text('Maximum 500 characters'), findsOneWidget);
      expect(find.text('Use a value from 1900 to 2100.'), findsNWidgets(2));
      expect(find.text('Use a value from 1 to 12.'), findsNWidgets(2));
    });

    testWidgets('read-only item disables every field and switch', (
      tester,
    ) async {
      await tester.pumpWidget(
        app(
          buildForm: (_) => CustomItemForm(
            item: customItem(),
            format: 'ENTRIES',
            writable: false,
          ),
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
        tester
            .widgetList<SwitchListTile>(find.byType(SwitchListTile))
            .every((field) => field.onChanged == null),
        isTrue,
      );
    });

    testWidgets('back navigation confirms before discarding item edits', (
      tester,
    ) async {
      Json? returned;
      await tester.pumpWidget(
        app(
          buildForm: (_) => CustomItemForm(
            item: customItem(),
            format: 'INLINE',
            writable: true,
          ),
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);
      await enterField(tester, 'title', 'Edited item');

      await tester.tap(find.byType(BackButton));
      await tester.pumpAndSettle();
      expect(find.text('Discard changes?'), findsOneWidget);
      await tester.tap(find.text('Discard'));
      await tester.pumpAndSettle();
      expect(returned, isNull);
    });
  });
}
