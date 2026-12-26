import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/data/live_api.dart';
import 'package:vitae_mobile/features/profile_dialog.dart';

Widget _app({
  required String action,
  required ValueChanged<Json?> onResult,
  String currentName = 'Current profile',
  int applications = 3,
  int searches = 2,
  String fallbackName = 'Default profile',
  double textScale = 1,
}) => MaterialApp(
  builder: (context, child) => MediaQuery(
    data: MediaQuery.of(
      context,
    ).copyWith(textScaler: TextScaler.linear(textScale)),
    child: child!,
  ),
  home: Scaffold(
    body: Builder(
      builder: (context) => Center(
        child: TextButton(
          onPressed: () async {
            final result = await showDialog<Json>(
              context: context,
              builder: (_) => ProfileDialog(
                action: action,
                currentName: currentName,
                applications: applications,
                searches: searches,
                fallbackName: fallbackName,
              ),
            );
            onResult(result);
          },
          child: const Text('Open profile dialog'),
        ),
      ),
    ),
  ),
);

Future<void> _openDialog(
  WidgetTester tester, {
  required String action,
  required ValueChanged<Json?> onResult,
  String currentName = 'Current profile',
  int applications = 3,
  int searches = 2,
  String fallbackName = 'Default profile',
  double textScale = 1,
}) async {
  await tester.pumpWidget(
    _app(
      action: action,
      currentName: currentName,
      applications: applications,
      searches: searches,
      fallbackName: fallbackName,
      textScale: textScale,
      onResult: onResult,
    ),
  );
  await tester.tap(find.text('Open profile dialog'));
  await tester.pumpAndSettle();
}

Future<void> _chooseLevel(
  WidgetTester tester,
  String fieldKey,
  String label,
) async {
  final field = find.byKey(ValueKey(fieldKey));
  await tester.ensureVisible(field);
  await tester.tap(field);
  await tester.pumpAndSettle();
  await tester.tap(find.text(label).last);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets(
    'CREATE validates name and both levels, then returns the command',
    (tester) async {
      Json? result;
      await _openDialog(
        tester,
        action: 'CREATE',
        onResult: (value) => result = value,
      );

      final confirm = find.byKey(const ValueKey('profile-dialog-confirm'));
      await tester.tap(confirm);
      await tester.pumpAndSettle();
      expect(find.text('Enter a profile name.'), findsOneWidget);
      expect(find.text('Choose a starting level.'), findsOneWidget);
      expect(find.text('Choose a target level.'), findsOneWidget);
      expect(result, isNull);

      final name = find.byKey(const ValueKey('profile-dialog-name'));
      await tester.enterText(name, '  Product strategist  ');
      expect(profileLevels, hasLength(5));
      await _chooseLevel(tester, 'profile-dialog-from', 'Mid level');
      await _chooseLevel(tester, 'profile-dialog-to', 'Senior');
      await tester.tap(confirm);
      await tester.pumpAndSettle();

      expect(result, {
        'action': 'CREATE',
        'name': 'Product strategist',
        'levels': {'from': 'mid', 'to': 'senior'},
      });
    },
  );

  testWidgets('COPY identifies its source and asks only for a new name', (
    tester,
  ) async {
    Json? result;
    await _openDialog(
      tester,
      action: 'COPY',
      currentName: 'Operations lead',
      onResult: (value) => result = value,
    );

    expect(find.text('Source profile: Operations lead'), findsOneWidget);
    expect(find.text('New profile name'), findsOneWidget);
    expect(find.byKey(const ValueKey('profile-dialog-from')), findsNothing);
    expect(find.byKey(const ValueKey('profile-dialog-to')), findsNothing);

    await tester.enterText(
      find.byKey(const ValueKey('profile-dialog-name')),
      '  Operations lead — copy  ',
    );
    await tester.tap(find.byKey(const ValueKey('profile-dialog-confirm')));
    await tester.pumpAndSettle();

    expect(result, {'action': 'COPY', 'name': 'Operations lead — copy'});
  });

  testWidgets('RENAME prefills the current name and returns a trimmed name', (
    tester,
  ) async {
    Json? result;
    await _openDialog(
      tester,
      action: 'RENAME',
      currentName: 'Research',
      onResult: (value) => result = value,
    );

    final field = find.byKey(const ValueKey('profile-dialog-name'));
    expect(tester.widget<TextFormField>(field).controller!.text, 'Research');
    await tester.enterText(field, '  Research & policy  ');
    await tester.tap(find.byKey(const ValueKey('profile-dialog-confirm')));
    await tester.pumpAndSettle();

    expect(result, {'action': 'RENAME', 'name': 'Research & policy'});
  });

  testWidgets(
    'validate trimmed UTF-16 length and NUL without silently truncating',
    (tester) async {
      Json? result;
      await _openDialog(
        tester,
        action: 'COPY',
        onResult: (value) => result = value,
      );

      final field = find.byKey(const ValueKey('profile-dialog-name'));
      final pasted = '${'a' * 58}😀x';
      expect(pasted.length, 61);
      await tester.enterText(field, pasted);
      final confirm = find.byKey(const ValueKey('profile-dialog-confirm'));
      await tester.tap(confirm);
      await tester.pumpAndSettle();
      expect(find.text('Shorten the profile name.'), findsOneWidget);
      expect(tester.widget<TextFormField>(field).controller!.text, pasted);

      await tester.enterText(field, 'Safe\u0000 name');
      await tester.tap(confirm);
      await tester.pumpAndSettle();
      expect(find.text('Remove the invalid character.'), findsOneWidget);
      expect(result, isNull);

      final valid = '${'a' * 58}😀';
      await tester.enterText(field, '  $valid  ');
      await tester.tap(confirm);
      await tester.pumpAndSettle();
      expect(result, {'action': 'COPY', 'name': valid});
    },
  );

  testWidgets('DELETE explains what is removed and reassigned, then confirms', (
    tester,
  ) async {
    Json? result;
    await _openDialog(
      tester,
      action: 'DELETE',
      currentName: 'Old profile',
      applications: 4,
      searches: 7,
      fallbackName: 'Main profile',
      onResult: (value) => result = value,
    );

    expect(
      find.text(
        'Profile sections, settings, and posting scores will be '
        'permanently removed.',
      ),
      findsOneWidget,
    );
    expect(
      find.text('7 agent searches will be reassigned to “Main profile”.'),
      findsOneWidget,
    );
    expect(
      find.text('4 applications and their documents will be retained.'),
      findsOneWidget,
    );

    final confirm = find.byKey(const ValueKey('profile-dialog-confirm'));
    expect(tester.widget<FilledButton>(confirm).onPressed, isNull);
    await tester.tap(
      find.byKey(const ValueKey('profile-dialog-delete-confirmation')),
    );
    await tester.pumpAndSettle();
    expect(tester.widget<FilledButton>(confirm).onPressed, isNotNull);
    await tester.tap(confirm);
    await tester.pumpAndSettle();

    expect(result, {'action': 'DELETE', 'confirm': true});
  });

  testWidgets('Cancel returns null', (tester) async {
    Json? result = {'action': 'stale'};
    await _openDialog(
      tester,
      action: 'CREATE',
      onResult: (value) => result = value,
    );
    await tester.tap(find.byKey(const ValueKey('profile-dialog-cancel')));
    await tester.pumpAndSettle();

    expect(result, isNull);
  });

  testWidgets('CREATE remains usable on a narrow, enlarged screen', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(320, 480));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    Json? result;
    await _openDialog(
      tester,
      action: 'CREATE',
      textScale: 1.5,
      onResult: (value) => result = value,
    );
    expect(tester.takeException(), isNull);

    final name = find.byKey(const ValueKey('profile-dialog-name'));
    await tester.ensureVisible(name);
    await tester.enterText(name, 'Accessible profile');
    await _chooseLevel(tester, 'profile-dialog-from', 'Entry level');
    await _chooseLevel(tester, 'profile-dialog-to', 'Lead or director');

    final confirm = find.byKey(const ValueKey('profile-dialog-confirm'));
    await tester.ensureVisible(confirm);
    await tester.tap(confirm);
    await tester.pumpAndSettle();

    expect(result, {
      'action': 'CREATE',
      'name': 'Accessible profile',
      'levels': {'from': 'junior', 'to': 'lead'},
    });
    expect(tester.takeException(), isNull);
  });
}
