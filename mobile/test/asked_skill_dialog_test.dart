import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:vitae_mobile/features/asked_skill_dialog.dart';

Widget app({
  required Map<String, String> roles,
  required ValueChanged<AskedSkillAnswer?> onResult,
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
            final result = await showDialog<AskedSkillAnswer>(
              context: context,
              builder: (_) =>
                  AskedSkillDialog(skill: 'Incident response', roles: roles),
            );
            onResult(result);
          },
          child: const Text('Open dialog'),
        ),
      ),
    ),
  ),
);

Future<void> openDialog(
  WidgetTester tester, {
  required Map<String, String> roles,
  required ValueChanged<AskedSkillAnswer?> onResult,
  double textScale = 1,
}) async {
  await tester.pumpWidget(
    app(roles: roles, onResult: onResult, textScale: textScale),
  );
  await tester.tap(find.text('Open dialog'));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('defaults to profile only and returns no evidence', (
    tester,
  ) async {
    AskedSkillAnswer? result;
    await openDialog(
      tester,
      roles: const {'role-a': 'Research analyst'},
      onResult: (value) => result = value,
    );

    expect(find.text('Profile only'), findsOneWidget);
    expect(find.text('Research analyst'), findsOneWidget);
    expect(find.byKey(const ValueKey('asked-skill-evidence')), findsNothing);

    await tester.tap(find.byKey(const ValueKey('asked-skill-add')));
    await tester.pumpAndSettle();

    expect(result, isNotNull);
    expect(result!.roleId, isNull);
    expect(result!.did, isEmpty);
  });

  testWidgets('a paid role allows optional evidence and trims it on return', (
    tester,
  ) async {
    AskedSkillAnswer? result;
    await openDialog(
      tester,
      roles: const {'role-a': 'Research analyst'},
      onResult: (value) => result = value,
    );

    await tester.tap(find.byKey(const ValueKey('asked-skill-role-role-a')));
    await tester.pumpAndSettle();

    final evidence = find.byKey(const ValueKey('asked-skill-evidence'));
    expect(evidence, findsOneWidget);
    await tester.enterText(evidence, '  Led customer onboarding  ');
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('asked-skill-add')));
    await tester.pumpAndSettle();

    expect(result!.roleId, 'role-a');
    expect(result!.did, 'Led customer onboarding');
  });

  testWidgets('switching back to profile never returns entered evidence', (
    tester,
  ) async {
    AskedSkillAnswer? result;
    await openDialog(
      tester,
      roles: const {'role-a': 'Research analyst'},
      onResult: (value) => result = value,
    );

    await tester.tap(find.byKey(const ValueKey('asked-skill-role-role-a')));
    await tester.pumpAndSettle();
    final evidence = find.byKey(const ValueKey('asked-skill-evidence'));
    await tester.enterText(evidence, 'Evidence for the role');
    await tester.pump();

    await tester.tap(find.byKey(const ValueKey('asked-skill-profile')));
    await tester.pumpAndSettle();
    expect(evidence, findsNothing);

    await tester.tap(find.byKey(const ValueKey('asked-skill-add')));
    await tester.pumpAndSettle();

    expect(result!.roleId, isNull);
    expect(result!.did, isEmpty);
  });

  testWidgets('switching roles keeps evidence with its original role', (
    tester,
  ) async {
    await openDialog(
      tester,
      roles: const {'a': 'Platform', 'b': 'Support'},
      onResult: (_) {},
    );
    final field = find.byKey(const ValueKey('asked-skill-evidence'));
    Future<void> select(String id) async {
      await tester.tap(find.byKey(ValueKey('asked-skill-role-$id')));
      await tester.pumpAndSettle();
    }

    await select('a');
    await tester.enterText(field, 'Platform work');
    await select('b');
    expect(tester.widget<TextField>(field).controller!.text, isEmpty);
    await select('a');
    expect(tester.widget<TextField>(field).controller!.text, 'Platform work');
  });

  testWidgets('evidence is limited to 500 UTF-16 code units', (tester) async {
    AskedSkillAnswer? result;
    await openDialog(
      tester,
      roles: const {'role-a': 'Research analyst'},
      onResult: (value) => result = value,
    );

    await tester.tap(find.byKey(const ValueKey('asked-skill-role-role-a')));
    await tester.pumpAndSettle();
    final evidence = find.byKey(const ValueKey('asked-skill-evidence'));
    final overLimit = '${'a' * 498}😀x';
    expect(overLimit.length, 501);

    await tester.enterText(evidence, overLimit);
    await tester.pump();
    final field = tester.widget<TextField>(evidence);
    expect(field.controller!.text.length, 500);
    expect(field.controller!.text.endsWith('😀'), isTrue);

    await tester.tap(find.byKey(const ValueKey('asked-skill-add')));
    await tester.pumpAndSettle();
    expect(result!.did.length, 500);
  });

  testWidgets('Cancel returns null', (tester) async {
    AskedSkillAnswer? result = const AskedSkillAnswer(
      roleId: 'stale',
      did: 'stale',
    );
    await openDialog(
      tester,
      roles: const {},
      onResult: (value) => result = value,
    );

    await tester.tap(find.byKey(const ValueKey('asked-skill-cancel')));
    await tester.pumpAndSettle();

    expect(result, isNull);
  });

  testWidgets(
    'long role lists and large text remain scrollable on small screens',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(320, 480));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      AskedSkillAnswer? result;
      final roles = {
        for (var index = 0; index < 8; index++)
          'role-$index': 'Role $index with a long, descriptive label',
      };
      await openDialog(
        tester,
        roles: roles,
        onResult: (value) => result = value,
        textScale: 2,
      );

      expect(tester.takeException(), isNull);
      final lastRole = find.byKey(const ValueKey('asked-skill-role-role-7'));
      await tester.ensureVisible(lastRole);
      await tester.pumpAndSettle();
      expect(lastRole, findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.tap(lastRole);
      await tester.pumpAndSettle();
      final add = find.byKey(const ValueKey('asked-skill-add'));
      await tester.ensureVisible(add);
      await tester.tap(add);
      await tester.pumpAndSettle();

      expect(result?.roleId, 'role-7');
      expect(tester.takeException(), isNull);
    },
  );
}
