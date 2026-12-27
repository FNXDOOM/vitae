import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/workspace_postings.dart';

Json posting(
  String id, {
  String title = 'Product designer',
  String company = 'Northwind',
  String place = 'Berlin',
  String source = 'Board',
  bool saved = false,
  bool seen = true,
  bool archived = false,
  bool dismissed = false,
  String reason = '',
  int merged = 1,
}) => {
  'id': id,
  'title': title,
  'company': company,
  'place': place,
  'source': source,
  'saved': saved,
  'seen': seen,
  'archived': archived,
  'dismissed': dismissed,
  'reason': reason,
  'merged': merged,
};

Json panelData({List<Json> items = const [], List<Json> searches = const []}) =>
    {'items': items, 'searches': searches};

Widget app({
  Json? data,
  bool writable = true,
  bool destructive = false,
  required ValueChanged<Json> submit,
}) => MaterialApp(
  home: Scaffold(
    body: PostingsPanel(
      data: data ?? panelData(),
      writable: writable,
      destructive: destructive,
      submit: submit,
    ),
  ),
);

Future<void> visible(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'combining searches preserves library order and deduplicates bulk IDs',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        app(
          data: panelData(
            items: [
              {
                ...posting('recent', seen: false),
                'sources': ['Board'],
                'finds': ['s1'],
                'findOrder': [5],
              },
              {
                ...posting('both', seen: false),
                'finds': ['s1', 's2'],
                'findOrder': [0, 3],
              },
              {
                ...posting('old', seen: false),
                'finds': ['s2'],
                'findOrder': [2],
              },
              posting('neither', seen: false),
            ],
            searches: [
              {'id': 's1', 'keywords': 'Research'},
              {'id': 's2', 'keywords': 'Engineering'},
            ],
          ),
          submit: commands.add,
        ),
      );
      Future<void> tap(Finder target) async {
        await visible(tester, target.last);
        await tester.tap(target.last);
        await tester.pumpAndSettle();
      }

      await tap(find.text('Sort and filter'));
      await tap(find.text('All searches'));
      await tap(find.text('Research').hitTestable());
      await tap(find.byKey(const ValueKey('postings-mark-filtered-seen')));
      expect(commands.single['ids'], ['both', 'recent']);
      expect(find.text('Combine searches'), findsOneWidget);
      await tap(find.text('Combine searches'));
      await tap(find.byKey(const ValueKey('include-search-s2')));
      await tap(find.text('Apply filters'));
      await tap(find.byKey(const ValueKey('postings-mark-filtered-seen')));
      expect(commands.last['ids'], ['recent', 'both', 'old']);
    },
  );
  testWidgets('library pages keep the filtered set for bulk changes', (
    tester,
  ) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      app(
        data: panelData(
          items: [for (var n = 0; n < 51; n++) posting('item$n', seen: false)],
        ),
        submit: commands.add,
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('posting-item50')), findsNothing);
    final next = find.text('Next 50');
    await visible(tester, next);
    await tester.tap(next);
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('posting-item50')), findsOneWidget);
    final seen = find.byKey(const ValueKey('postings-mark-filtered-seen'));
    await visible(tester, seen);
    await tester.tap(seen);
    expect(commands.single['ids'], hasLength(51));
  });
  testWidgets(
    'coverage applies to filtered bulk actions across merged sources',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        app(
          data: panelData(
            items: [
              {
                ...posting('low', seen: false),
                'sources': ['A'],
                'total': 3,
                'covered': 1,
              },
              {
                ...posting('high', seen: false),
                'sources': ['A', 'B'],
                'total': 3,
                'covered': 2,
              },
            ],
          ),
          submit: commands.add,
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(Finder finder) async {
        await visible(tester, finder.last);
        await tester.tap(finder.last);
        await tester.pumpAndSettle();
      }

      await tap(find.text('Sort and filter'));
      await tap(find.byType(DropdownButtonFormField<double>));
      await tap(find.text('At least two thirds'));
      await tap(find.byKey(const ValueKey('postings-mark-filtered-seen')));
      expect(commands.single, {
        'action': 'SEEN',
        'ids': ['high'],
      });
    },
  );
  testWidgets('narrow read-only layout wraps content and exposes no actions', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(320, 760));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      app(
        writable: false,
        destructive: true,
        data: panelData(
          items: [
            posting(
              'long',
              title:
                  'A very long product design role with an unusually detailed title',
              company:
                  'A company name that should wrap instead of overflowing the screen',
              source: 'An unusually long source name',
              merged: 3,
            ),
          ],
          searches: [
            {'id': 'search-1', 'keywords': 'Product design'},
          ],
        ),
        submit: (_) => fail('Read-only panels must not submit commands.'),
      ),
    );
    await tester.pumpAndSettle();

    expect(
      find.textContaining('very long product design role'),
      findsOneWidget,
    );
    expect(find.text('Save'), findsNothing);
    expect(find.text('Dismiss'), findsNothing);
    expect(find.text('Add a position'), findsNothing);
    expect(find.text('Paste for later'), findsNothing);
    expect(find.text('Delete search'), findsNothing);
    expect(
      find.byKey(const ValueKey('postings-remove-filtered')),
      findsNothing,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('text and state filters only change the local visible list', (
    tester,
  ) async {
    await tester.pumpWidget(
      app(
        data: panelData(
          items: [
            posting('open', title: 'Open role', company: 'Northwind'),
            posting('saved', title: 'Saved role', company: 'Acme', saved: true),
            posting(
              'dismissed',
              title: 'Dismissed role',
              dismissed: true,
              reason: 'Not a fit',
            ),
            posting('archived', title: 'Archived role', archived: true),
          ],
        ),
        submit: (_) {},
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('posting-open')), findsOneWidget);
    expect(find.byKey(const ValueKey('posting-saved')), findsOneWidget);
    expect(find.byKey(const ValueKey('posting-dismissed')), findsOneWidget);
    expect(find.byKey(const ValueKey('posting-archived')), findsOneWidget);

    await tester.enterText(
      find.byKey(const ValueKey('postings-filter')),
      'northwind',
    );
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('posting-open')), findsOneWidget);
    expect(find.byKey(const ValueKey('posting-saved')), findsNothing);

    await tester.enterText(find.byKey(const ValueKey('postings-filter')), '');
    await tester.tap(find.byKey(const ValueKey('postings-filter-saved')));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('posting-saved')), findsOneWidget);
    expect(find.byKey(const ValueKey('posting-open')), findsNothing);

    await tester.tap(find.byKey(const ValueKey('postings-filter-dismissed')));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('posting-dismissed')), findsOneWidget);
    expect(find.byKey(const ValueKey('posting-saved')), findsNothing);
  });

  testWidgets('posting actions submit their exact command shapes', (
    tester,
  ) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      app(
        data: panelData(
          items: [
            posting('open', seen: false, merged: 2),
            posting(
              'dismissed',
              title: 'Dismissed role',
              dismissed: true,
              reason: 'Old reason',
            ),
          ],
        ),
        submit: commands.add,
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const ValueKey('save-open')));
    await tester.tap(find.byKey(const ValueKey('dismiss-open')));
    await tester.tap(find.byKey(const ValueKey('split-open')));
    final restoreSaved = find.byKey(const ValueKey('restore-saved-dismissed'));
    await visible(tester, restoreSaved);
    await tester.tap(restoreSaved);
    final editReason = find.byKey(const ValueKey('edit-reason-dismissed'));
    await visible(tester, editReason);
    await tester.tap(editReason);
    await tester.pumpAndSettle();
    final reasonField = find.byKey(const ValueKey('reason-dismissed'));
    await visible(tester, reasonField);
    expect(tester.widget<TextField>(reasonField).maxLength, 1000);
    await tester.enterText(reasonField, 'Changed reason');
    final saveReason = find.byKey(const ValueKey('save-reason-dismissed'));
    await visible(tester, saveReason);
    await tester.tap(saveReason);

    expect(commands, [
      {'action': 'SAVE', 'id': 'open'},
      {'action': 'DISMISS', 'id': 'open'},
      {'action': 'SPLIT', 'id': 'open'},
      {'action': 'RESTORE', 'id': 'dismissed', 'saved': true},
      {'action': 'REASON', 'id': 'dismissed', 'reason': 'Changed reason'},
    ]);
  });

  testWidgets('reason text is limited to 1000 characters', (tester) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      app(
        data: panelData(items: [posting('dismissed', dismissed: true)]),
        submit: commands.add,
      ),
    );
    await tester.pumpAndSettle();

    final editReason = find.byKey(const ValueKey('edit-reason-dismissed'));
    await visible(tester, editReason);
    await tester.tap(editReason);
    await tester.pumpAndSettle();
    final reasonField = find.byKey(const ValueKey('reason-dismissed'));
    await visible(tester, reasonField);
    await tester.enterText(reasonField, 'r' * 1001);
    await tester.pumpAndSettle();
    final textField = tester.widget<TextField>(reasonField);
    expect(textField.maxLength, 1000);
    expect(textField.controller!.text.length, lessThanOrEqualTo(1000));

    final saveReason = find.byKey(const ValueKey('save-reason-dismissed'));
    await visible(tester, saveReason);
    await tester.tap(saveReason);
    expect(commands.single['action'], 'REASON');
    expect(
      (commands.single['reason'] as String).length,
      lessThanOrEqualTo(1000),
    );
  });

  testWidgets('bulk commands use the exact filtered IDs', (tester) async {
    final commands = <Json>[];
    await tester.pumpWidget(
      app(
        destructive: true,
        data: panelData(
          items: [
            posting('new-open', title: 'First', seen: false),
            posting('already-seen', title: 'Second', seen: true),
            posting(
              'archived-a',
              title: 'Archived A',
              seen: false,
              archived: true,
            ),
            posting(
              'archived-b',
              title: 'Archived B',
              seen: true,
              archived: true,
            ),
          ],
        ),
        submit: commands.add,
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const ValueKey('postings-mark-filtered-seen')));
    await tester.pumpAndSettle();
    expect(commands.single, {
      'action': 'SEEN',
      'ids': ['new-open', 'archived-a'],
    });

    await tester.tap(find.byKey(const ValueKey('postings-filter-archived')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('postings-move-filtered-back')));
    await tester.pumpAndSettle();
    expect(commands[1], {
      'action': 'MOVE_BACK',
      'ids': ['archived-a', 'archived-b'],
    });

    await tester.tap(find.byKey(const ValueKey('postings-remove-filtered')));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('No search will bring them back.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Remove postings'));
    await tester.pumpAndSettle();
    expect(commands[2], {
      'action': 'REMOVE',
      'ids': ['archived-a', 'archived-b'],
      'confirm': true,
    });
  });

  testWidgets(
    'destructive actions require permission and explicit confirmation',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(
        app(
          destructive: true,
          data: panelData(
            searches: [
              {'id': 'search-1', 'keywords': 'UX designer'},
            ],
          ),
          submit: commands.add,
        ),
      );
      await tester.pumpAndSettle();

      final deleteButton = find.byKey(const ValueKey('delete-search-search-1'));
      await tester.tap(deleteButton);
      await tester.pumpAndSettle();
      expect(
        find.textContaining('Postings already saved stay in Saved.'),
        findsOneWidget,
      );
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(commands, isEmpty);

      await tester.tap(deleteButton);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete search').last);
      await tester.pumpAndSettle();
      expect(commands, [
        {'action': 'DELETE_SEARCH', 'id': 'search-1', 'confirm': true},
      ]);
    },
  );

  testWidgets(
    'destructive controls stay hidden without destructive permission',
    (tester) async {
      await tester.pumpWidget(
        app(
          writable: true,
          destructive: false,
          data: panelData(
            items: [posting('archived', archived: true)],
            searches: [
              {'id': 'search-1', 'keywords': 'UX designer'},
            ],
          ),
          submit: (_) {},
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('postings-remove-filtered')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('delete-search-search-1')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('postings-move-filtered-back')),
        findsOneWidget,
      );
    },
  );

  testWidgets(
    'bulk commands over 500 items are disabled instead of truncated',
    (tester) async {
      final items = [
        for (var index = 0; index < 501; index++)
          posting('archived-$index', archived: true, seen: true),
      ];
      final commands = <Json>[];
      await tester.pumpWidget(
        app(
          destructive: true,
          data: panelData(items: items),
          submit: commands.add,
        ),
      );
      await tester.pumpAndSettle();

      final move = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('postings-move-filtered-back')),
      );
      final remove = tester.widget<FilledButton>(
        find.byKey(const ValueKey('postings-remove-filtered')),
      );
      expect(move.onPressed, isNull);
      expect(remove.onPressed, isNull);
      expect(
        find.text('Narrow the filter to 500 postings or fewer.'),
        findsOneWidget,
      );
      expect(commands, isEmpty);
    },
  );

  testWidgets('manual add validates required identity and web links', (
    tester,
  ) async {
    final commands = <Json>[];
    await tester.pumpWidget(app(writable: true, submit: commands.add));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('toggle-add-position')));
    await tester.pumpAndSettle();

    final add = find.byKey(const ValueKey('add-position-submit'));
    await visible(tester, add);
    await tester.tap(add);
    await tester.pumpAndSettle();
    expect(find.text('Give the title or the company.'), findsWidgets);
    expect(commands, isEmpty);

    final title = find.byKey(const ValueKey('add-title'));
    await visible(tester, title);
    await tester.enterText(title, ' Product designer ');
    final url = find.byKey(const ValueKey('add-url'));
    await visible(tester, url);
    await tester.enterText(url, 'not a web address');
    await visible(tester, add);
    await tester.tap(add);
    await tester.pumpAndSettle();
    expect(find.text("That link isn't a web address."), findsOneWidget);
    expect(commands, isEmpty);

    await visible(tester, url);
    await tester.enterText(url, 'https://jobs.example/role');
    final place = find.byKey(const ValueKey('add-place'));
    await visible(tester, place);
    await tester.enterText(place, ' Hamburg ');
    final salary = find.byKey(const ValueKey('add-salary'));
    await visible(tester, salary);
    await tester.enterText(salary, '€80k');
    final description = find.byKey(const ValueKey('add-description'));
    await visible(tester, description);
    await tester.enterText(description, 'A new role.');
    await visible(tester, add);
    await tester.tap(add);
    await tester.pumpAndSettle();

    expect(commands, [
      {
        'action': 'ADD',
        'title': 'Product designer',
        'company': '',
        'url': 'https://jobs.example/role',
        'place': 'Hamburg',
        'salary': '€80k',
        'description': 'A new role.',
      },
    ]);
  });

  testWidgets(
    'paste for later is distinct, requires text, and submits only a PASTE command',
    (tester) async {
      final commands = <Json>[];
      await tester.pumpWidget(app(writable: true, submit: commands.add));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('toggle-paste-position')));
      await tester.pumpAndSettle();

      expect(
        find.textContaining('deduplicates by description'),
        findsOneWidget,
      );
      expect(
        find.textContaining('not sent to an AI or scoring provider'),
        findsOneWidget,
      );
      final submit = find.byKey(const ValueKey('paste-position-submit'));
      await visible(tester, submit);
      await tester.tap(submit);
      await tester.pumpAndSettle();
      expect(find.text('Paste the posting text first.'), findsOneWidget);
      expect(commands, isEmpty);

      final description = find.byKey(const ValueKey('paste-description'));
      await visible(tester, description);
      await tester.enterText(description, 'The exact pasted posting text.');
      final mode = find.byKey(const ValueKey('paste-mode'));
      await visible(tester, mode);
      final modeField = tester.widget<TextFormField>(mode);
      await tester.enterText(mode, 'm' * 201);
      await tester.pumpAndSettle();
      expect(modeField.controller!.text.length, 200);
      await tester.enterText(mode, 'Hybrid');
      await visible(tester, submit);
      await tester.tap(submit);
      await tester.pumpAndSettle();

      expect(commands, [
        {
          'action': 'PASTE',
          'title': '',
          'company': '',
          'place': '',
          'salary': '',
          'url': '',
          'description': 'The exact pasted posting text.',
          'mode': 'Hybrid',
        },
      ]);
    },
  );
}
