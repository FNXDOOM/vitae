import '../design/tokens.dart';
import 'demo_data.dart';

DateTime calendarDay(DateTime day, int offset) =>
    DateTime(day.year, day.month, day.day + offset);

typedef Funnel = ({int sent, int heardBack, int interviews, int offers});
typedef Priority = ({String id, String reason, DateTime? due});
typedef InboxHeader = ({String applicationId, String subject, DateTime sentAt});
typedef LiveDaybookData = ({
  List<ApplicationItem> items,
  LiveDashboard dashboard,
  String period,
  void Function(String) changePeriod,
  void Function(ApplicationItem) open,
});

class LiveDashboard {
  LiveDashboard.fromJson(Map<String, dynamic> data, String profile) {
    if (data['profileId'] != profile) {
      throw const FormatException('Wrong dashboard scope.');
    }
    for (final key in ['all', '30d', '90d']) {
      final row = data[key] as Map;
      final counts = (
        sent: row['sent'] as int,
        heardBack: row['heardBack'] as int,
        interviews: row['interviews'] as int,
        offers: row['offers'] as int,
      );
      if (counts.sent < counts.heardBack ||
          counts.heardBack < counts.interviews ||
          counts.interviews < counts.offers ||
          counts.offers < 0) {
        throw const FormatException('Invalid dashboard figures.');
      }
      periods[key] = counts;
    }
    for (final row in data['priorities'] as List) {
      final reason = switch (row['action']) {
        'SEND' => 'Mark as sent once you apply',
        'FINISH' => 'Finish your draft',
        'REVIEW' => 'Review your offer',
        'PREPARE' => 'Prepare for your interview',
        'SCHEDULE' => 'Add an interview date',
        'UPDATE' => 'How did your interview go?',
        'FOLLOW_UP' => 'Follow up',
        _ => throw const FormatException('Unknown dashboard action.'),
      };
      final day = row['day'] as String?;
      final at = row['at'] as String?;
      final due = day != null
          ? DateTime.parse(day)
          : at == null
          ? null
          : DateTime.parse(at).toLocal();
      priorities.add((id: row['id'] as String, reason: reason, due: due));
    }
  }
  final periods = <String, Funnel>{};
  final priorities = <Priority>[];
}

List<CalendarEntry> liveEvents(List<ApplicationItem> items, DateTime day) {
  final events = <CalendarEntry>[];
  for (final item in items) {
    final interview = item.stage == DossierStage.interview;
    final date = interview
        ? item.interviewAt
        : item.stage == DossierStage.draft
        ? item.deadline
        : null;
    if (date == null || dayOnly(date) != dayOnly(day)) continue;
    events.add(
      CalendarEntry(
        id: item.id,
        applicationId: item.id,
        title: item.company.isEmpty ? item.role : item.company,
        subtitle: [
          interview ? 'Interview' : 'Apply by',
          if (item.company.isNotEmpty) item.role,
        ].join(' · '),
        date: date,
        startMinutes: interview ? date.hour * 60 + date.minute : -1,
        durationMinutes: 0,
        stage: item.stage,
      ),
    );
  }
  return events..sort((a, b) => a.startMinutes.compareTo(b.startMinutes));
}
