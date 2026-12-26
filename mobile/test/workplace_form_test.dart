import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/data/workplace_countries.dart';
import 'package:vitae_mobile/features/workplace_form.dart';

Json workplace({
  List<String> modes = const ['ONSITE', 'HYBRID', 'REMOTE'],
  int radiusKm = 50,
  List<String> otherPlaces = const [],
  String remoteOpenTo = 'country',
  List<String> remoteCountries = const [],
  bool relocate = false,
  List<String> relocatePlaces = const [],
}) => {
  'modes': modes,
  'radiusKm': radiusKm,
  'otherPlaces': otherPlaces,
  'remoteOpenTo': remoteOpenTo,
  'remoteCountries': remoteCountries,
  'relocate': relocate,
  'relocatePlaces': relocatePlaces,
};

Widget app({
  required Json initial,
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
                builder: (_) =>
                    WorkplaceForm(initial: initial, writable: writable),
              ),
            );
            onResult(result);
          },
          child: const Text('Open workplace'),
        ),
      ),
    ),
  ),
);

Future<void> openForm(WidgetTester tester) async {
  await tester.tap(find.text('Open workplace'));
  await tester.pumpAndSettle();
}

Future<void> save(WidgetTester tester) async {
  final finder = find.text('Save workplace');
  await tester.ensureVisible(finder);
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

Future<void> chooseDropdown(WidgetTester tester, Key key, String option) async {
  final field = find.byKey(key);
  await tester.ensureVisible(field);
  await tester.tap(field);
  await tester.pumpAndSettle();
  await tester.tap(find.text(option).last);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('other edits preserve untouched legacy place lists and modes', (
    tester,
  ) async {
    final initial = workplace(
      modes: ['REMOTE', 'REMOTE'],
      radiusKm: 25,
      otherPlaces: ['West; Central', 'Paris', 'Paris'],
      relocatePlaces: ['A;B'],
    );
    Json? returned;
    await tester.pumpWidget(
      app(
        initial: initial,
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);
    await chooseDropdown(
      tester,
      const ValueKey('workplace-remote-open-to'),
      'Employers anywhere',
    );
    await save(tester);
    expect(returned, {...initial, 'remoteOpenTo': 'anywhere'});
  });

  testWidgets(
    'Save workplace returns complete validated data and trims/deduplicates places',
    (tester) async {
      Json? returned;
      await tester.pumpWidget(
        app(
          initial: workplace(modes: const ['ONSITE', 'REMOTE']),
          writable: true,
          onResult: (value) => returned = value,
        ),
      );
      await openForm(tester);

      await chooseDropdown(
        tester,
        const ValueKey('workplace-radius'),
        'Within 100 km',
      );
      final otherPlaces = find.byKey(const ValueKey('workplace-other-places'));
      await tester.ensureVisible(otherPlaces);
      await tester.enterText(otherPlaces, ' Paris ; Berlin\nParis\n ');
      await chooseDropdown(
        tester,
        const ValueKey('workplace-relocate'),
        'Yes, to',
      );
      final relocatePlaces = find.byKey(
        const ValueKey('workplace-relocate-places'),
      );
      await tester.ensureVisible(relocatePlaces);
      await tester.enterText(relocatePlaces, ' Tokyo\n Berlin;Tokyo ');
      await save(tester);

      expect(returned, {
        'modes': ['ONSITE', 'REMOTE'],
        'radiusKm': 100,
        'otherPlaces': ['Paris', 'Berlin'],
        'remoteOpenTo': 'country',
        'remoteCountries': <String>[],
        'relocate': true,
        'relocatePlaces': ['Tokyo', 'Berlin'],
      });
    },
  );

  testWidgets('country picker labels known codes and preserves unknown codes', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        initial: workplace(
          modes: const ['REMOTE'],
          remoteOpenTo: 'countries',
          remoteCountries: const ['zz', 'de'],
        ),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    expect(find.text('ZZ'), findsOneWidget);
    expect(find.text('Germany'), findsOneWidget);
    await chooseDropdown(
      tester,
      const ValueKey('workplace-add-country-2'),
      'Afghanistan',
    );
    await save(tester);

    expect(returned, {
      'modes': ['REMOTE'],
      'radiusKm': 50,
      'otherPlaces': <String>[],
      'remoteOpenTo': 'countries',
      'remoteCountries': ['zz', 'de', 'af'],
      'relocate': false,
      'relocatePlaces': <String>[],
    });
    expect(workplaceCountryName('de'), 'Germany');
    expect(workplaceCountryName('zz'), 'ZZ');
  });

  testWidgets('hiding choices does not clear their saved values', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        initial: workplace(
          modes: const ['ONSITE', 'REMOTE'],
          radiusKm: 100,
          otherPlaces: const ['Berlin'],
          remoteOpenTo: 'countries',
          remoteCountries: const ['zz'],
          relocate: true,
          relocatePlaces: const ['Tokyo'],
        ),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    await tester.tap(find.byKey(const ValueKey('workplace-mode-ONSITE')));
    await tester.pumpAndSettle();
    await chooseDropdown(
      tester,
      const ValueKey('workplace-remote-open-to'),
      'Employers anywhere',
    );
    await chooseDropdown(tester, const ValueKey('workplace-relocate'), 'No');
    await save(tester);

    expect(returned, {
      'modes': ['REMOTE'],
      'radiusKm': 100,
      'otherPlaces': ['Berlin'],
      'remoteOpenTo': 'anywhere',
      'remoteCountries': ['zz'],
      'relocate': false,
      'relocatePlaces': ['Tokyo'],
    });
  });

  testWidgets('read-only state shows a notice and disables edits', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(initial: workplace(), writable: false, onResult: (_) {}),
    );
    await openForm(tester);

    expect(find.textContaining('Read-only access.'), findsOneWidget);
    expect(find.text('Save workplace'), findsNothing);
    expect(
      tester
          .widgetList<TextField>(find.byType(TextField))
          .every((field) => field.readOnly),
      isTrue,
    );
    expect(
      tester
          .widgetList<CheckboxListTile>(find.byType(CheckboxListTile))
          .every((field) => field.onChanged == null),
      isTrue,
    );
  });

  testWidgets('place limits block Save instead of dropping entries', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        initial: workplace(modes: const ['ONSITE']),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);

    final otherPlaces = find.byKey(const ValueKey('workplace-other-places'));
    final tooMany = List.generate(21, (index) => 'Place $index').join('\n');
    await tester.ensureVisible(otherPlaces);
    await tester.enterText(otherPlaces, tooMany);
    await tester.pump();
    await save(tester);

    expect(
      find.text('Enter no more than 20 different places.'),
      findsOneWidget,
    );
    expect(returned, isNull);
    expect(tester.widget<TextFormField>(otherPlaces).controller!.text, tooMany);

    await tester.enterText(otherPlaces, List.filled(101, 'x').join());
    await tester.pump();
    await save(tester);
    expect(
      find.text('Each place must be 100 characters or fewer.'),
      findsOneWidget,
    );
    expect(returned, isNull);
  });

  testWidgets('back confirms unsaved edits and cancellation returns null', (
    tester,
  ) async {
    Json? returned;
    await tester.pumpWidget(
      app(
        initial: workplace(modes: const ['ONSITE']),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);
    final field = find.byKey(const ValueKey('workplace-other-places'));
    await tester.ensureVisible(field);
    await tester.enterText(field, 'Paris');
    await tester.pump();
    expect(tester.widget<TextFormField>(field).controller!.text, 'Paris');
    expect(
      tester.widget<PopScope<Json>>(find.byType(PopScope<Json>)).canPop,
      isFalse,
    );

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    expect(find.text('Discard changes?'), findsOneWidget);
    await tester.tap(find.text('Keep editing'));
    await tester.pumpAndSettle();
    expect(find.text('Workplace'), findsOneWidget);

    await tester.tap(find.byType(BackButton));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    expect(returned, isNull);
  });

  testWidgets('Cancel without edits returns null', (tester) async {
    Json? returned = workplace();
    await tester.pumpWidget(
      app(
        initial: workplace(),
        writable: true,
        onResult: (value) => returned = value,
      ),
    );
    await openForm(tester);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();

    expect(returned, isNull);
    expect(find.text('Workplace'), findsNothing);
  });

  testWidgets('layout remains usable on a narrow screen', (tester) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(320, 720);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    await tester.pumpWidget(
      app(initial: workplace(), writable: true, onResult: (_) {}),
    );
    await openForm(tester);

    expect(find.text('Save workplace'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
