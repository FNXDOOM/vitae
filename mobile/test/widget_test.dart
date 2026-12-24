import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:vitae_mobile/data/demo_data.dart';
import 'package:vitae_mobile/design/tokens.dart';
import 'package:vitae_mobile/main.dart';

void main() {
  testWidgets('Daybook opens and navigates to Week Ahead', (tester) async {
    await tester.binding.setSurfaceSize(const Size(390, 844));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final controller = AppearanceController();
    final repository = DemoRepository(now: DateTime(2026, 12, 16, 9));
    await tester.pumpWidget(
      DossierApp(controller: controller, repository: repository),
    );
    await tester.pump(const Duration(milliseconds: 900));

    expect(find.textContaining('Good'), findsOneWidget);
    expect(find.text('Northstar Health'), findsWidgets);
    expect(find.text('Needs you'), findsOneWidget);

    await tester.tap(find.byTooltip('Week ahead'));
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('Week ahead'), findsOneWidget);
    expect(find.text('Northstar Health'), findsWidgets);
  });

  testWidgets('Track shows folders and opens an application', (tester) async {
    await tester.binding.setSurfaceSize(const Size(390, 844));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final controller = AppearanceController();
    final repository = DemoRepository(now: DateTime(2026, 12, 16, 9));
    await tester.pumpWidget(
      DossierApp(controller: controller, repository: repository),
    );
    await tester.pump(const Duration(milliseconds: 900));

    await tester.tap(find.text('Track').last);
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('Applications'), findsOneWidget);
    expect(find.text('Offer'), findsWidgets);

    await tester.tap(find.text('Oaken Studio').first);
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.text('Oaken Studio'), findsWidgets);
  });

  test('repository keeps application and calendar state together', () {
    final repository = DemoRepository(now: DateTime(2026, 12, 16, 9));
    repository.moveApplication('brightline', DossierStage.interview);
    expect(
      repository.applicationById('brightline')?.stage,
      DossierStage.interview,
    );

    repository.updateInterview(
      applicationId: 'brightline',
      at: DateTime(2026, 12, 18, 13, 30),
      minutes: 30,
      place: 'Meet',
      people: 'A. Recruiter',
    );
    final events = repository.eventsForDate(DateTime(2026, 12, 18));
    expect(events.any((event) => event.applicationId == 'brightline'), isTrue);
    expect(repository.applicationById('brightline')?.interviewPlace, 'Meet');
  });

  test('new tracked applications and saved jobs are reversible', () {
    final repository = DemoRepository(now: DateTime(2026, 12, 16, 9));
    final id = repository.addApplication(
      company: 'Example Co',
      role: 'Designer',
    );
    expect(repository.applicationById(id)?.company, 'Example Co');
    repository.toggleJobSaved('fieldwork');
    expect(repository.savedJobs.any((job) => job.id == 'fieldwork'), isTrue);
    repository.skipJob('fieldwork');
    expect(repository.visibleJobs.any((job) => job.id == 'fieldwork'), isFalse);
    repository.undoSkip('fieldwork');
    expect(repository.visibleJobs.any((job) => job.id == 'fieldwork'), isTrue);
  });
}
