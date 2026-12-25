import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/features/entry_order_dialog.dart';

Widget app({
  required Map<String, String> labels,
  required bool manual,
  required ValueChanged<List<String>?> onResult,
  double textScale = 1,
}) => MaterialApp(
  builder: (context, child) => MediaQuery(
    data: MediaQuery.of(
      context,
    ).copyWith(textScaler: TextScaler.linear(textScale)),
    child: child!,
  ),
  home: Builder(
    builder: (context) => Scaffold(
      body: Center(
        child: TextButton(
          onPressed: () async {
            final result = await showDialog<List<String>>(
              context: context,
              builder: (_) => EntryOrderDialog(labels: labels, manual: manual),
            );
            onResult(result);
          },
          child: const Text('Open order'),
        ),
      ),
    ),
  ),
);

Future<void> openDialog(
  WidgetTester tester, {
  required Map<String, String> labels,
  required bool manual,
  required ValueChanged<List<String>?> onResult,
  double textScale = 1,
}) async {
  await tester.pumpWidget(
    app(
      labels: labels,
      manual: manual,
      onResult: onResult,
      textScale: textScale,
    ),
  );
  await tester.tap(find.text('Open order'));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('moves entries and saves the complete displayed order', (
    tester,
  ) async {
    List<String>? result;
    await openDialog(
      tester,
      labels: const {
        'newest': 'Newest entry',
        'older': 'Older entry',
        'undated': 'Undated entry',
      },
      manual: true,
      onResult: (value) => result = value,
    );

    expect(
      find.byKey(const ValueKey('entry-order-item-newest')),
      findsOneWidget,
    );
    expect(find.byTooltip('Move Newest entry up'), findsOneWidget);
    expect(find.byTooltip('Move Newest entry down'), findsOneWidget);
    expect(
      tester
          .widget<IconButton>(
            find.byKey(const ValueKey('entry-order-move-up-newest')),
          )
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<IconButton>(
            find.byKey(const ValueKey('entry-order-move-down-undated')),
          )
          .onPressed,
      isNull,
    );

    await tester.tap(find.byKey(const ValueKey('entry-order-move-up-undated')));
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('entry-order-save')));
    await tester.pumpAndSettle();

    expect(result, ['newest', 'undated', 'older']);
  });

  testWidgets('date-sorted entries can be moved into manual order', (
    tester,
  ) async {
    List<String>? result;
    await openDialog(
      tester,
      labels: const {'one': 'One', 'two': 'Two'},
      manual: false,
      onResult: (value) => result = value,
    );

    expect(find.text('Sort by date'), findsNothing);
    await tester.tap(find.byKey(const ValueKey('entry-order-move-down-one')));
    await tester.pump();
    expect(find.text('Sort by date'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('entry-order-save')));
    await tester.pumpAndSettle();
    expect(result, ['two', 'one']);
  });

  testWidgets('Sort by date returns an empty list from manual order', (
    tester,
  ) async {
    List<String>? result;
    await openDialog(
      tester,
      labels: const {'one': 'One', 'two': 'Two'},
      manual: true,
      onResult: (value) => result = value,
    );

    await tester.tap(find.byKey(const ValueKey('entry-order-sort-by-date')));
    await tester.pumpAndSettle();

    expect(result, isEmpty);
  });

  testWidgets('empty manual order cannot be saved', (tester) async {
    List<String>? result;
    await openDialog(
      tester,
      labels: const {},
      manual: true,
      onResult: (value) => result = value,
    );

    expect(find.text('No entries to arrange.'), findsOneWidget);
    expect(
      tester
          .widget<FilledButton>(find.byKey(const ValueKey('entry-order-save')))
          .onPressed,
      isNull,
    );

    await tester.tap(find.byKey(const ValueKey('entry-order-sort-by-date')));
    await tester.pumpAndSettle();
    expect(result, isEmpty);
  });

  testWidgets('Cancel and system back both dismiss without a result', (
    tester,
  ) async {
    List<String>? result = ['not-dismissed'];
    const labels = {'one': 'One'};

    await openDialog(
      tester,
      labels: labels,
      manual: false,
      onResult: (value) => result = value,
    );
    await tester.tap(find.byKey(const ValueKey('entry-order-cancel')));
    await tester.pumpAndSettle();
    expect(result, isNull);

    result = ['not-dismissed'];
    await tester.tap(find.text('Open order'));
    await tester.pumpAndSettle();
    await tester.binding.handlePopRoute();
    await tester.pumpAndSettle();
    expect(result, isNull);
  });

  testWidgets('small screens and large text can scroll the whole order', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(320, 560));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    List<String>? result;
    final labels = {
      for (var index = 0; index < 10; index++)
        'entry-$index': 'Entry $index with a longer label',
    };
    await openDialog(
      tester,
      labels: labels,
      manual: true,
      onResult: (value) => result = value,
      textScale: 2,
    );

    expect(tester.takeException(), isNull);
    final lastEntry = find.byKey(
      const ValueKey('entry-order-move-down-entry-9'),
    );
    await tester.ensureVisible(lastEntry);
    await tester.pumpAndSettle();
    expect(lastEntry, findsOneWidget);
    expect(tester.takeException(), isNull);

    final save = find.byKey(const ValueKey('entry-order-save'));
    await tester.ensureVisible(save);
    await tester.tap(save);
    await tester.pumpAndSettle();
    expect(result, labels.keys.toList());
    expect(tester.takeException(), isNull);
  });
}
