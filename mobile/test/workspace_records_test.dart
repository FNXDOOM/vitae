import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/workspace_records.dart';

Widget panelHost(Widget child) => MaterialApp(
  theme: ThemeData(useMaterial3: true),
  home: Scaffold(
    body: ListView(padding: const EdgeInsets.all(12), children: [child]),
  ),
);

Json startupRow({
  String id = 'startup-1',
  String company = 'Northstar Health',
  String summary = 'A small team building practical tools.',
  String status = 'NEW',
  String notes = 'Check the product team.',
}) => {
  'id': id,
  'company': company,
  'summary': summary,
  'status': status,
  'notes': notes,
};

Json applicationRow({
  String id = 'application-1',
  String company = 'Northstar Health',
  String title = 'Product Designer',
  String role = 'Lead product design',
  String status = 'SENT',
  bool archived = false,
  String undoStatus = 'DRAFT',
}) => {
  'id': id,
  'company': company,
  'title': title,
  'role': role,
  'status': status,
  'archived': archived,
  'undoStatus': undoStatus,
};

void main() {
  testWidgets('empty panels show ready states without nesting a ListView', (
    tester,
  ) async {
    await tester.pumpWidget(
      panelHost(
        const StartupsPanel(
          data: {'items': []},
          writable: true,
          destructive: false,
          submit: _ignore,
        ),
      ),
    );

    expect(find.text('Startups'), findsOneWidget);
    expect(find.text('No startups yet'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(StartupsPanel),
        matching: find.byType(ListView),
      ),
      findsNothing,
    );

    await tester.pumpWidget(
      panelHost(
        const ApplicationsPanel(
          data: {'items': []},
          writable: true,
          destructive: false,
          submit: _ignore,
        ),
      ),
    );
    expect(find.text('Applications'), findsOneWidget);
    expect(find.text('No applications yet'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(ApplicationsPanel),
        matching: find.byType(ListView),
      ),
      findsNothing,
    );
  });

  testWidgets('startup changes submit only after their relevant actions', (
    tester,
  ) async {
    final submissions = <Json>[];
    await tester.pumpWidget(
      panelHost(
        StartupsPanel(
          data: {
            'items': [
              startupRow(
                company: 'Northstar Health and Community Research Cooperative',
                summary:
                    'A very long posting summary that should reflow instead of '
                    'forcing the narrow panel wider.',
              ),
            ],
          },
          writable: true,
          destructive: true,
          submit: submissions.add,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);

    await tester.tap(find.byKey(const ValueKey('startup-status-startup-1')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Contacted').last);
    await tester.pumpAndSettle();
    expect(submissions, [
      {'action': 'STATUS', 'id': 'startup-1', 'status': 'CONTACTED'},
    ]);

    final notes = find.byKey(const ValueKey('startup-notes-startup-1'));
    await tester.ensureVisible(notes);
    await tester.enterText(notes, 'Follow up after the intro.');
    await tester.pump();
    final saveNotes = find.byKey(
      const ValueKey('startup-save-notes-startup-1'),
    );
    await tester.ensureVisible(saveNotes);
    await tester.tap(saveNotes);
    await tester.pump();
    expect(submissions.last, {
      'action': 'NOTES',
      'id': 'startup-1',
      'notes': 'Follow up after the intro.',
    });

    final remove = find.byKey(const ValueKey('startup-remove-startup-1'));
    await tester.ensureVisible(remove);
    await tester.tap(remove);
    await tester.pumpAndSettle();
    expect(
      find.textContaining('excluded from future refreshes'),
      findsOneWidget,
    );
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(submissions, hasLength(2));

    await tester.ensureVisible(remove);
    await tester.tap(remove);
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('startup-remove-confirm')));
    await tester.pumpAndSettle();
    expect(submissions.last, {
      'action': 'REMOVE',
      'id': 'startup-1',
      'confirm': true,
    });
  });

  testWidgets('startup notes are limited to 5000 UTF-16 code units', (
    tester,
  ) async {
    Json? submitted;
    await tester.pumpWidget(
      panelHost(
        StartupsPanel(
          data: {
            'items': [startupRow(notes: '')],
          },
          writable: true,
          destructive: false,
          submit: (value) => submitted = value,
        ),
      ),
    );
    final notes = find.byKey(const ValueKey('startup-notes-startup-1'));
    await tester.ensureVisible(notes);
    await tester.enterText(notes, List.filled(2501, '😀').join());
    await tester.pump();
    final save = find.byKey(const ValueKey('startup-save-notes-startup-1'));
    await tester.ensureVisible(save);
    await tester.tap(save);
    await tester.pump();

    expect((submitted?['notes'] as String).length, 5000);
    expect(submitted?['notes'], List.filled(2500, '😀').join());
  });

  testWidgets('read-only panels keep records visible and disable writes', (
    tester,
  ) async {
    await tester.pumpWidget(
      panelHost(
        StartupsPanel(
          data: {
            'items': [startupRow()],
          },
          writable: false,
          destructive: true,
          submit: _failIfCalled,
        ),
      ),
    );
    expect(
      find.text('Read-only access. Editing actions are disabled.'),
      findsOneWidget,
    );
    expect(
      tester
          .widget<DropdownButton<String>>(
            find.byKey(const ValueKey('startup-status-startup-1')),
          )
          .onChanged,
      isNull,
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(const ValueKey('startup-notes-startup-1')),
          )
          .readOnly,
      isTrue,
    );
    expect(
      tester
          .widget<TextButton>(
            find.byKey(const ValueKey('startup-save-notes-startup-1')),
          )
          .onPressed,
      isNull,
    );
    expect(
      tester
          .widget<TextButton>(
            find.byKey(const ValueKey('startup-remove-startup-1')),
          )
          .onPressed,
      isNull,
    );

    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [applicationRow()],
          },
          writable: false,
          destructive: true,
          submit: _failIfCalled,
        ),
      ),
    );
    expect(find.text('Northstar Health'), findsOneWidget);
    for (final key in [
      'application-archive-application-1',
      'application-undo-application-1',
      'application-delete-application-1',
    ]) {
      expect(
        tester.widget<TextButton>(find.byKey(ValueKey(key))).onPressed,
        isNull,
      );
    }
  });

  testWidgets('application search and status filters narrow the visible list', (
    tester,
  ) async {
    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [
              applicationRow(company: 'Northstar Health'),
              applicationRow(
                id: 'application-2',
                company: 'Paperclip Studio',
                title: 'Research Lead',
                status: 'ACCEPTED',
                undoStatus: 'OFFER',
              ),
            ],
          },
          writable: true,
          destructive: false,
          submit: _ignore,
        ),
      ),
    );

    await tester.enterText(
      find.byKey(const ValueKey('application-search')),
      'paperclip',
    );
    await tester.pump();
    expect(find.text('Paperclip Studio'), findsOneWidget);
    expect(find.text('Northstar Health'), findsNothing);

    await tester.enterText(
      find.byKey(const ValueKey('application-search')),
      '',
    );
    await tester.pump();
    await tester.tap(find.widgetWithText(ChoiceChip, 'Accepted'));
    await tester.pump();
    expect(find.text('Paperclip Studio'), findsOneWidget);
    expect(find.text('Northstar Health'), findsNothing);
  });

  testWidgets('archive is a callback and leaves the supplied row untouched', (
    tester,
  ) async {
    final submissions = <Json>[];
    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [applicationRow()],
          },
          writable: true,
          destructive: false,
          submit: submissions.add,
        ),
      ),
    );

    await tester.tap(
      find.byKey(const ValueKey('application-archive-application-1')),
    );
    await tester.pump();
    expect(submissions, [
      {'action': 'ARCHIVE', 'id': 'application-1', 'archived': true},
    ]);
    expect(find.text('Northstar Health'), findsOneWidget);
    expect(find.text('Archive'), findsOneWidget);
  });

  testWidgets('undo and destructive actions follow the supplied capabilities', (
    tester,
  ) async {
    await tester.pumpWidget(
      panelHost(
        StartupsPanel(
          data: {
            'items': [startupRow()],
          },
          writable: true,
          destructive: false,
          submit: _failIfCalled,
        ),
      ),
    );
    expect(
      find.byKey(const ValueKey('startup-remove-startup-1')),
      findsNothing,
    );

    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [applicationRow(undoStatus: '')],
          },
          writable: true,
          destructive: false,
          submit: _failIfCalled,
        ),
      ),
    );
    expect(
      find.byKey(const ValueKey('application-undo-application-1')),
      findsNothing,
    );
    expect(
      find.byKey(const ValueKey('application-delete-application-1')),
      findsNothing,
    );
  });

  testWidgets('undo and delete require explicit confirmations', (tester) async {
    final submissions = <Json>[];
    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [applicationRow()],
          },
          writable: true,
          destructive: true,
          submit: submissions.add,
        ),
      ),
    );

    final undo = find.byKey(const ValueKey('application-undo-application-1'));
    await tester.ensureVisible(undo);
    await tester.tap(undo);
    await tester.pumpAndSettle();
    expect(
      find.textContaining('sent date and sending method will be cleared'),
      findsOneWidget,
    );
    expect(find.textContaining('current profile again'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(submissions, isEmpty);

    await tester.ensureVisible(undo);
    await tester.tap(undo);
    await tester.pumpAndSettle();
    await tester.tap(
      find.byKey(const ValueKey('application-undo-confirm-application-1')),
    );
    await tester.pumpAndSettle();
    expect(submissions.single, {
      'action': 'UNDO',
      'id': 'application-1',
      'confirm': true,
    });

    final delete = find.byKey(
      const ValueKey('application-delete-application-1'),
    );
    await tester.ensureVisible(delete);
    await tester.tap(delete);
    await tester.pumpAndSettle();
    expect(
      find.textContaining('This action cannot be undone.'),
      findsOneWidget,
    );
    await tester.tap(
      find.byKey(const ValueKey('application-delete-confirm-application-1')),
    );
    await tester.pumpAndSettle();
    expect(submissions.last, {
      'action': 'DELETE',
      'id': 'application-1',
      'confirm': true,
    });
  });

  testWidgets('archived applications can be filtered and restored', (
    tester,
  ) async {
    final submissions = <Json>[];
    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [applicationRow(archived: true, undoStatus: 'SENT')],
          },
          writable: true,
          destructive: false,
          submit: submissions.add,
        ),
      ),
    );

    expect(find.text('Northstar Health'), findsNothing);
    await tester.tap(
      find.byKey(const ValueKey('application-visibility-archived')),
    );
    await tester.pump();
    expect(find.text('Northstar Health'), findsOneWidget);
    expect(
      find.byKey(const ValueKey('application-undo-application-1')),
      findsNothing,
    );
    await tester.tap(
      find.byKey(const ValueKey('application-archive-application-1')),
    );
    await tester.pump();
    expect(submissions, [
      {'action': 'ARCHIVE', 'id': 'application-1', 'archived': false},
    ]);
  });

  testWidgets('both panels reflow on a narrow screen with long record text', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(320, 760));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      panelHost(
        ApplicationsPanel(
          data: {
            'items': [
              applicationRow(
                company: 'Northstar Health and Community Research Cooperative',
                title:
                    'Senior Product Designer for a long-running interdisciplinary '
                    'healthcare research platform',
                role:
                    'Collaborates with distributed clinicians and researchers '
                    'across several teams.',
              ),
            ],
          },
          writable: true,
          destructive: true,
          submit: _ignore,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);

    await tester.pumpWidget(
      panelHost(
        StartupsPanel(
          data: {
            'items': [
              startupRow(
                company: 'Northstar Health and Community Research Cooperative',
                summary:
                    'A long summary with enough words to wrap across the '
                    'available width on a narrow phone.',
              ),
            ],
          },
          writable: true,
          destructive: false,
          submit: _ignore,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
  });
}

void _ignore(Json _) {}

void _failIfCalled(Json _) {
  fail('A read-only panel submitted a write.');
}
