import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/workspace_facts.dart';

Json factsData({
  List<Json> items = const [],
  String applicationId = 'app-1',
  bool undo = false,
}) => {'items': items, 'applicationId': applicationId, 'undo': undo};

Widget panelApp({
  required Json data,
  bool writable = true,
  bool destructive = false,
  required ValueChanged<Json> submit,
}) => MaterialApp(
  home: Scaffold(
    body: ListView(
      padding: const EdgeInsets.all(16),
      children: [
        FactsPanel(
          data: data,
          writable: writable,
          destructive: destructive,
          submit: submit,
        ),
      ],
    ),
  ),
);

void main() {
  testWidgets('read-only mode disables all mutation controls', (tester) async {
    await tester.pumpWidget(
      panelApp(
        data: factsData(
          items: [
            {'id': 'f1', 'text': 'A useful fact'},
          ],
          undo: true,
        ),
        writable: false,
        submit: (_) => fail('read-only panel must not submit'),
      ),
    );

    expect(
      tester
          .widget<TextButton>(find.byKey(const ValueKey('facts-edit-f1')))
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<TextButton>(find.byKey(const ValueKey('facts-remove-f1')))
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<OutlinedButton>(find.byKey(const ValueKey('facts-add')))
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<TextButton>(find.byKey(const ValueKey('facts-undo')))
          .onPressed,
      isNull,
    );
  });

  testWidgets('add submits the exact text and allows an empty fact', (
    tester,
  ) async {
    final submitted = <Json>[];
    await tester.pumpWidget(panelApp(data: factsData(), submit: submitted.add));

    await tester.tap(find.byKey(const ValueKey('facts-add')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('facts-save')));
    await tester.pumpAndSettle();

    expect(submitted, [
      {'action': 'ADD', 'text': ''},
    ]);
  });

  testWidgets(
    'edit, remove and undo dispatch exact actions without local edits',
    (tester) async {
      final submitted = <Json>[];
      final initial = factsData(
        items: [
          {'id': 'f1', 'text': 'Original'},
        ],
        undo: true,
      );
      await tester.pumpWidget(panelApp(data: initial, submit: submitted.add));

      await tester.tap(find.byKey(const ValueKey('facts-edit-f1')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('facts-editor')),
        'Revised',
      );
      await tester.tap(find.byKey(const ValueKey('facts-save')));
      await tester.pumpAndSettle();
      expect(submitted, [
        {'action': 'EDIT', 'id': 'f1', 'text': 'Revised'},
      ]);
      expect(find.text('Original'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('facts-remove-f1')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('facts-undo')));
      await tester.pumpAndSettle();

      expect(submitted, [
        {'action': 'EDIT', 'id': 'f1', 'text': 'Revised'},
        {'action': 'REMOVE', 'id': 'f1'},
        {'action': 'UNDO'},
      ]);
      expect(find.text('Original'), findsOneWidget);
    },
  );

  testWidgets(
    'shared mutations require confirmation and include confirmShared',
    (tester) async {
      final submitted = <Json>[];
      await tester.pumpWidget(
        panelApp(
          data: factsData(applicationId: ''),
          submit: submitted.add,
        ),
      );

      await tester.tap(find.byKey(const ValueKey('facts-add')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('facts-editor')),
        'Shared note',
      );
      await tester.tap(find.byKey(const ValueKey('facts-save')));
      await tester.pumpAndSettle();

      expect(submitted, isEmpty);
      expect(find.text('Change shared facts?'), findsOneWidget);
      await tester.tap(find.text('Cancel').last);
      await tester.pumpAndSettle();
      expect(submitted, isEmpty);

      await tester.tap(find.byKey(const ValueKey('facts-save')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Continue'));
      await tester.pumpAndSettle();

      expect(submitted, [
        {'action': 'ADD', 'text': 'Shared note', 'confirmShared': true},
      ]);
    },
  );

  testWidgets('does not allow a 51st fact', (tester) async {
    await tester.pumpWidget(
      panelApp(
        data: factsData(
          items: List.generate(
            50,
            (index) => {'id': 'f$index', 'text': 'Fact $index'},
          ),
        ),
        submit: (_) => fail('the add action must be disabled at the limit'),
      ),
    );

    expect(
      tester
          .widget<OutlinedButton>(find.byKey(const ValueKey('facts-add')))
          .onPressed,
      isNull,
    );
    expect(
      find.text('You can keep up to 50 facts. Remove one to add another.'),
      findsOneWidget,
    );
  });

  testWidgets('field validation uses the 1000 UTF-16 code unit limit', (
    tester,
  ) async {
    final submitted = <Json>[];
    await tester.pumpWidget(
      panelApp(
        data: factsData(
          items: [
            {'id': 'f1', 'text': 'Existing'},
          ],
        ),
        submit: submitted.add,
      ),
    );

    await tester.tap(find.byKey(const ValueKey('facts-edit-f1')));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.byKey(const ValueKey('facts-editor')),
      List.filled(501, '😀').join(),
    );
    await tester.tap(find.byKey(const ValueKey('facts-save')));
    await tester.pumpAndSettle();

    expect(
      find.text('Keep each fact to 1,000 UTF-16 code units or fewer.'),
      findsOneWidget,
    );
    expect(submitted, isEmpty);

    await tester.enterText(
      find.byKey(const ValueKey('facts-editor')),
      List.filled(500, '😀').join(),
    );
    await tester.tap(find.byKey(const ValueKey('facts-save')));
    await tester.pumpAndSettle();
    expect(submitted, [
      {'action': 'EDIT', 'id': 'f1', 'text': List.filled(500, '😀').join()},
    ]);
  });

  testWidgets('new data is reflected without optimistic local state', (
    tester,
  ) async {
    final submitted = <Json>[];
    await tester.pumpWidget(
      panelApp(
        data: factsData(
          items: [
            {'id': 'f1', 'text': 'Before refresh'},
          ],
        ),
        submit: submitted.add,
      ),
    );
    await tester.pumpWidget(
      panelApp(
        data: factsData(
          items: [
            {'id': 'f1', 'text': 'After refresh'},
            {'id': 'f2', 'text': 'Added elsewhere'},
          ],
          undo: true,
        ),
        submit: submitted.add,
      ),
    );

    expect(find.text('Before refresh'), findsNothing);
    expect(find.text('After refresh'), findsOneWidget);
    expect(find.text('Added elsewhere'), findsOneWidget);
    expect(find.byKey(const ValueKey('facts-undo')), findsOneWidget);
    expect(submitted, isEmpty);
  });

  testWidgets('layout fits a narrow screen', (tester) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(320, 720);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    await tester.pumpWidget(
      panelApp(
        data: factsData(
          items: [
            {
              'id': 'f1',
              'text':
                  'A long fact that wraps across a narrow display without '
                  'pushing the controls out of view.',
            },
          ],
          undo: true,
        ),
        submit: (_) {},
      ),
    );

    expect(find.text('Add a fact'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
