import 'package:flutter/foundation.dart';

import '../design/tokens.dart';

DateTime dayOnly(DateTime value) {
  return DateTime(value.year, value.month, value.day);
}

String formatClock(DateTime value) {
  final hour = value.hour % 12 == 0 ? 12 : value.hour % 12;
  final minute = value.minute.toString().padLeft(2, '0');
  final suffix = value.hour < 12 ? 'AM' : 'PM';
  return '$hour:$minute $suffix';
}

String formatShortDate(DateTime value) {
  const months = <String>[
    'Jan',
    'Feb',
    'Mar',
    'Apr',
    'May',
    'Jun',
    'Jul',
    'Aug',
    'Sep',
    'Oct',
    'Nov',
    'Dec',
  ];
  return '${value.day} ${months[value.month - 1]}';
}

String formatLongDate(DateTime value) {
  const months = <String>[
    'January',
    'February',
    'March',
    'April',
    'May',
    'June',
    'July',
    'August',
    'September',
    'October',
    'November',
    'December',
  ];
  const weekdays = <String>[
    'Monday',
    'Tuesday',
    'Wednesday',
    'Thursday',
    'Friday',
    'Saturday',
    'Sunday',
  ];
  return '${weekdays[value.weekday - 1]}, ${value.day} ${months[value.month - 1]}';
}

@immutable
class ApplicationItem {
  const ApplicationItem({
    required this.id,
    required this.company,
    required this.role,
    required this.stage,
    this.storedRole,
    this.location = 'Remote',
    this.mode = 'Full time',
    this.salary = '',
    this.postingUrl = '',
    this.postingText = '',
    this.notes = '',
    this.matchScore,
    this.sentAt,
    this.deadline,
    this.interviewAt,
    this.interviewMinutes = 45,
    this.interviewPlace = '',
    this.interviewPeople = '',
    this.version = 1,
    this.revision,
  });

  final String id;
  final String company;
  final String role;
  // Live lists may show the application title in place of an empty role.
  final String? storedRole;
  final DossierStage stage;
  final String location;
  final String mode;
  final String salary;
  final String postingUrl;
  final String postingText;
  final String notes;
  final int? matchScore;
  final DateTime? sentAt;
  final DateTime? deadline;
  final DateTime? interviewAt;
  final int interviewMinutes;
  final String interviewPlace;
  final String interviewPeople;
  final int version;
  final String? revision;

  ApplicationItem copyWith({
    DossierStage? stage,
    String? notes,
    DateTime? interviewAt,
    int? interviewMinutes,
    String? interviewPlace,
    String? interviewPeople,
    int? version,
  }) {
    return ApplicationItem(
      id: id,
      revision: revision,
      company: company,
      role: role,
      storedRole: storedRole,
      stage: stage ?? this.stage,
      location: location,
      mode: mode,
      salary: salary,
      postingUrl: postingUrl,
      postingText: postingText,
      notes: notes ?? this.notes,
      matchScore: matchScore,
      sentAt: sentAt,
      deadline: deadline,
      interviewAt: interviewAt ?? this.interviewAt,
      interviewMinutes: interviewMinutes ?? this.interviewMinutes,
      interviewPlace: interviewPlace ?? this.interviewPlace,
      interviewPeople: interviewPeople ?? this.interviewPeople,
      version: version ?? this.version,
    );
  }
}

@immutable
class JobPost {
  const JobPost({
    required this.id,
    required this.company,
    required this.role,
    required this.location,
    required this.mode,
    required this.source,
    required this.postedLabel,
    required this.matchScore,
    required this.matchSummary,
    required this.requirements,
    this.saved = false,
    this.dismissed = false,
  });

  final String id;
  final String company;
  final String role;
  final String location;
  final String mode;
  final String source;
  final String postedLabel;
  final int matchScore;
  final String matchSummary;
  final List<String> requirements;
  final bool saved;
  final bool dismissed;

  JobPost copyWith({bool? saved, bool? dismissed}) {
    return JobPost(
      id: id,
      company: company,
      role: role,
      location: location,
      mode: mode,
      source: source,
      postedLabel: postedLabel,
      matchScore: matchScore,
      matchSummary: matchSummary,
      requirements: requirements,
      saved: saved ?? this.saved,
      dismissed: dismissed ?? this.dismissed,
    );
  }
}

@immutable
class MailThread {
  const MailThread({
    required this.id,
    required this.sender,
    required this.company,
    required this.subject,
    required this.preview,
    required this.body,
    required this.timeLabel,
    required this.stage,
    this.applicationId = '',
    this.unread = true,
    this.draft = '',
    this.demoConfirmed = false,
  });

  final String id;
  final String sender;
  final String company;
  final String subject;
  final String preview;
  final String body;
  final String timeLabel;
  final DossierStage stage;
  final String applicationId;
  final bool unread;
  final String draft;
  final bool demoConfirmed;

  MailThread copyWith({bool? unread, String? draft, bool? demoConfirmed}) {
    return MailThread(
      id: id,
      sender: sender,
      company: company,
      subject: subject,
      preview: preview,
      body: body,
      timeLabel: timeLabel,
      stage: stage,
      applicationId: applicationId,
      unread: unread ?? this.unread,
      draft: draft ?? this.draft,
      demoConfirmed: demoConfirmed ?? this.demoConfirmed,
    );
  }
}

@immutable
class CalendarEntry {
  const CalendarEntry({
    required this.id,
    required this.title,
    required this.subtitle,
    required this.date,
    required this.startMinutes,
    required this.durationMinutes,
    required this.stage,
    this.applicationId = '',
    this.place = '',
  });

  final String id;
  final String title;
  final String subtitle;
  final DateTime date;
  final int startMinutes;
  final int durationMinutes;
  final DossierStage stage;
  final String applicationId;
  final String place;

  String get timeLabel {
    if (startMinutes < 0) return 'All day';
    final hour = startMinutes ~/ 60;
    final minute = startMinutes % 60;
    final normalizedHour = hour % 12 == 0 ? 12 : hour % 12;
    final suffix = hour < 12 ? 'AM' : 'PM';
    return '$normalizedHour:${minute.toString().padLeft(2, '0')} $suffix';
  }

  CalendarEntry copyWith({
    DateTime? date,
    int? startMinutes,
    int? durationMinutes,
    String? place,
    String? subtitle,
  }) {
    return CalendarEntry(
      id: id,
      title: title,
      subtitle: subtitle ?? this.subtitle,
      date: date ?? this.date,
      startMinutes: startMinutes ?? this.startMinutes,
      durationMinutes: durationMinutes ?? this.durationMinutes,
      stage: stage,
      applicationId: applicationId,
      place: place ?? this.place,
    );
  }
}

class DemoRepository extends ChangeNotifier {
  DemoRepository({DateTime? now}) : _today = dayOnly(now ?? DateTime.now()) {
    final today = _today;
    _applications = <ApplicationItem>[
      ApplicationItem(
        id: 'oaken',
        company: 'Oaken Studio',
        role: 'Design Systems Lead',
        stage: DossierStage.offer,
        location: 'Amsterdam · Hybrid',
        mode: 'Full time',
        salary: '€78k–€88k',
        deadline: today.add(const Duration(days: 2)),
        matchScore: 94,
        notes: 'Review the offer and confirm the start date.',
        postingText:
            'Lead our design system practice and partner with product engineering.',
      ),
      ApplicationItem(
        id: 'northstar',
        company: 'Northstar Health',
        role: 'Lead Product Designer',
        stage: DossierStage.interview,
        location: 'Remote · Europe',
        mode: 'Full time',
        interviewAt: today.add(const Duration(hours: 14)),
        interviewMinutes: 45,
        interviewPlace: 'Google Meet',
        interviewPeople: 'Mira Chen',
        matchScore: 91,
        notes: 'Bring two case studies. Start with the dispatch workflow.',
        postingText:
            'Design calm, accessible tools for care teams and patients.',
      ),
      ApplicationItem(
        id: 'tidewater',
        company: 'Tidewater Energy',
        role: 'Senior UX Designer',
        stage: DossierStage.screening,
        location: 'Rotterdam · Hybrid',
        mode: 'Full time',
        interviewAt: today.add(const Duration(days: 1, hours: 11)),
        interviewMinutes: 30,
        interviewPlace: 'Phone',
        interviewPeople: 'Recruiting team',
        matchScore: 86,
        postingText:
            'Make complex energy data understandable for operational teams.',
      ),
      ApplicationItem(
        id: 'kestrel',
        company: 'Kestrel Maps',
        role: 'Product Designer, Mobile',
        stage: DossierStage.sent,
        location: 'Remote',
        mode: 'Full time',
        sentAt: today.subtract(const Duration(days: 3)),
        matchScore: 88,
        postingText: 'Craft mobile mapping experiences used in the field.',
      ),
      ApplicationItem(
        id: 'meridian',
        company: 'Meridian Bank',
        role: 'Product Designer, Onboarding',
        stage: DossierStage.sent,
        location: 'London · Hybrid',
        mode: 'Full time',
        sentAt: today.subtract(const Duration(days: 5)),
        matchScore: 81,
        postingText:
            'Improve activation and onboarding for small business customers.',
      ),
      ApplicationItem(
        id: 'brightline',
        company: 'Brightline Transit',
        role: 'Senior Service Designer',
        stage: DossierStage.draft,
        location: 'Utrecht · Hybrid',
        mode: 'Full time',
        deadline: today.add(const Duration(days: 4)),
        notes: 'Finish the cover letter before Friday.',
        postingText: 'Design better journeys across public transport services.',
      ),
      ApplicationItem(
        id: 'fieldnote',
        company: 'Fieldnote',
        role: 'Product Designer',
        stage: DossierStage.draft,
        location: 'Remote',
        mode: 'Contract',
        postingText: 'Turn field research into simple collaborative software.',
      ),
      ApplicationItem(
        id: 'parcelhub',
        company: 'Parcelhub',
        role: 'Senior Product Designer',
        stage: DossierStage.rejected,
        location: 'Berlin · Hybrid',
        mode: 'Full time',
        sentAt: today.subtract(const Duration(days: 18)),
      ),
      ApplicationItem(
        id: 'quill',
        company: 'Quill & Co',
        role: 'UX Designer',
        stage: DossierStage.declined,
        location: 'Remote',
        mode: 'Part time',
        sentAt: today.subtract(const Duration(days: 25)),
      ),
    ];
    _jobs = <JobPost>[
      const JobPost(
        id: 'fieldwork',
        company: 'Fieldwork',
        role: 'Senior Product Designer',
        location: 'Remote · Full time',
        mode: 'Remote',
        source: 'LinkedIn',
        postedLabel: '2h ago',
        matchScore: 92,
        matchSummary:
            'Your logistics work and design system experience match. They also ask for SQL.',
        requirements: <String>[
          '5+ years of product design',
          'Complex B2B tools',
          'Design systems',
          'User research',
          'Figma prototyping',
        ],
      ),
      const JobPost(
        id: 'forma',
        company: 'Forma Studio',
        role: 'Design Systems Lead',
        location: 'Berlin · Hybrid',
        mode: 'Hybrid',
        source: 'Company site',
        postedLabel: 'Yesterday',
        matchScore: 88,
        matchSummary:
            'Your component library and accessibility work fit this team. German is preferred.',
        requirements: <String>[
          'Design system leadership',
          'Accessibility',
          'Design engineering',
          'German preferred',
        ],
      ),
      const JobPost(
        id: 'atlas',
        company: 'Atlas Works',
        role: 'Product Designer',
        location: 'Remote · Full time',
        mode: 'Remote',
        source: 'Wellfound',
        postedLabel: '3d ago',
        matchScore: 84,
        matchSummary:
            'Your research and prototyping skills fit. They also want healthcare experience.',
        requirements: <String>[
          'Product strategy',
          'Prototyping',
          'Healthcare experience',
          'Workshop facilitation',
        ],
      ),
    ];
    _threads = <MailThread>[
      MailThread(
        id: 'northstar-mail',
        sender: 'Mira Chen',
        company: 'Northstar Health',
        subject: 'Portfolio interview',
        preview:
            'Could you bring two case studies to our conversation this afternoon?',
        body:
            'Hi Jane,\n\nCould you bring two case studies to our conversation this afternoon? We would love to hear how you worked with engineering.\n\nSee you at 2 PM,\nMira',
        timeLabel: '9:12 AM',
        stage: DossierStage.interview,
        applicationId: 'northstar',
      ),
      MailThread(
        id: 'oaken-mail',
        sender: 'Jonas Berg',
        company: 'Oaken Studio',
        subject: 'Your offer',
        preview: 'We are excited to share the details of your offer.',
        body:
            'Hi Jane,\n\nWe are excited to share the details of your offer. Please review the attached summary and let us know if you have any questions.\n\nBest,\nJonas',
        timeLabel: 'Yesterday',
        stage: DossierStage.offer,
        applicationId: 'oaken',
        unread: false,
      ),
      MailThread(
        id: 'tidewater-mail',
        sender: 'Recruiting team',
        company: 'Tidewater Energy',
        subject: 'Next steps',
        preview: 'Your screening call is confirmed for tomorrow.',
        body:
            'Hi Jane,\n\nYour screening call is confirmed for tomorrow at 11:00. We will send the calendar invitation shortly.\n\nRecruiting team',
        timeLabel: 'Monday',
        stage: DossierStage.screening,
        applicationId: 'tidewater',
        unread: false,
      ),
    ];
    _events = <CalendarEntry>[
      CalendarEntry(
        id: 'event-northstar',
        title: 'Northstar Health',
        subtitle: 'Interview · 45 min',
        date: today,
        startMinutes: 14 * 60,
        durationMinutes: 45,
        stage: DossierStage.interview,
        applicationId: 'northstar',
        place: 'Google Meet',
      ),
      CalendarEntry(
        id: 'event-oaken',
        title: 'Oaken Studio',
        subtitle: 'Review offer',
        date: today.add(const Duration(days: 2)),
        startMinutes: 16 * 60 + 30,
        durationMinutes: 30,
        stage: DossierStage.offer,
        applicationId: 'oaken',
      ),
      CalendarEntry(
        id: 'event-tidewater',
        title: 'Tidewater Energy',
        subtitle: 'Screening call · 30 min',
        date: today.add(const Duration(days: 1)),
        startMinutes: 11 * 60,
        durationMinutes: 30,
        stage: DossierStage.screening,
        applicationId: 'tidewater',
        place: 'Phone',
      ),
      CalendarEntry(
        id: 'event-prep',
        title: 'Portfolio prep',
        subtitle: 'Choose two case studies',
        date: today,
        startMinutes: 10 * 60 + 30,
        durationMinutes: 45,
        stage: DossierStage.draft,
      ),
    ];
  }

  final DateTime _today;
  late List<ApplicationItem> _applications;
  late List<JobPost> _jobs;
  late List<MailThread> _threads;
  late List<CalendarEntry> _events;
  int _nextId = 1;

  DateTime get today => _today;
  List<ApplicationItem> get applications => List.unmodifiable(_applications);
  List<JobPost> get jobs => List.unmodifiable(_jobs);
  List<MailThread> get threads => List.unmodifiable(_threads);
  List<CalendarEntry> get events => List.unmodifiable(_events);

  List<ApplicationItem> applicationsForStage(DossierStage stage) {
    return _applications.where((item) => item.stage == stage).toList();
  }

  ApplicationItem? applicationById(String id) {
    for (final item in _applications) {
      if (item.id == id) return item;
    }
    return null;
  }

  MailThread? threadById(String id) {
    for (final thread in _threads) {
      if (thread.id == id) return thread;
    }
    return null;
  }

  List<CalendarEntry> eventsForDate(DateTime date) {
    final day = dayOnly(date);
    final result = _events
        .where((event) => dayOnly(event.date) == day)
        .toList();
    result.sort((a, b) => a.startMinutes.compareTo(b.startMinutes));
    return result;
  }

  List<JobPost> get visibleJobs =>
      _jobs.where((job) => !job.dismissed).toList();
  List<JobPost> get savedJobs => _jobs.where((job) => job.saved).toList();

  void moveApplication(String id, DossierStage stage) {
    final index = _applications.indexWhere((item) => item.id == id);
    if (index < 0) return;
    final previous = _applications[index];
    final updated = previous.copyWith(stage: stage);
    _applications[index] = updated;
    _events.removeWhere((event) => event.applicationId == id);
    if (updated.interviewAt != null && stage == DossierStage.interview) {
      final at = updated.interviewAt!;
      _events.add(
        CalendarEntry(
          id: 'event-$id',
          title: updated.company,
          subtitle: 'Interview · ${updated.interviewMinutes} min',
          date: dayOnly(at),
          startMinutes: at.hour * 60 + at.minute,
          durationMinutes: updated.interviewMinutes,
          stage: stage,
          applicationId: id,
          place: updated.interviewPlace,
        ),
      );
    }
    notifyListeners();
  }

  void updateNotes(String id, String notes) {
    final index = _applications.indexWhere((item) => item.id == id);
    if (index < 0) return;
    _applications[index] = _applications[index].copyWith(notes: notes);
    notifyListeners();
  }

  String addApplication({
    required String company,
    required String role,
    DossierStage stage = DossierStage.draft,
  }) {
    final id = 'local-$_nextId';
    _nextId += 1;
    _applications.insert(
      0,
      ApplicationItem(
        id: id,
        company: company.trim(),
        role: role.trim(),
        stage: stage,
        notes: 'Created on mobile · demo data',
      ),
    );
    notifyListeners();
    return id;
  }

  void toggleJobSaved(String id) {
    final index = _jobs.indexWhere((job) => job.id == id);
    if (index < 0) return;
    _jobs[index] = _jobs[index].copyWith(saved: !_jobs[index].saved);
    notifyListeners();
  }

  void skipJob(String id) {
    final index = _jobs.indexWhere((job) => job.id == id);
    if (index < 0) return;
    _jobs[index] = _jobs[index].copyWith(dismissed: true);
    notifyListeners();
  }

  void undoSkip(String id) {
    final index = _jobs.indexWhere((job) => job.id == id);
    if (index < 0) return;
    _jobs[index] = _jobs[index].copyWith(dismissed: false);
    notifyListeners();
  }

  void resetJobs() {
    _jobs = _jobs.map((job) => job.copyWith(dismissed: false)).toList();
    notifyListeners();
  }

  void markThreadRead(String id) {
    final index = _threads.indexWhere((thread) => thread.id == id);
    if (index < 0 || !_threads[index].unread) return;
    _threads[index] = _threads[index].copyWith(unread: false);
    notifyListeners();
  }

  void saveDraft(String id, String draft) {
    final index = _threads.indexWhere((thread) => thread.id == id);
    if (index < 0) return;
    _threads[index] = _threads[index].copyWith(draft: draft);
    notifyListeners();
  }

  void confirmDemoSend(String id) {
    final index = _threads.indexWhere((thread) => thread.id == id);
    if (index < 0) return;
    _threads[index] = _threads[index].copyWith(demoConfirmed: true);
    notifyListeners();
  }

  void updateInterview({
    required String applicationId,
    required DateTime at,
    required int minutes,
    required String place,
    required String people,
  }) {
    final index = _applications.indexWhere((item) => item.id == applicationId);
    if (index < 0) return;
    final previous = _applications[index];
    _applications[index] = previous.copyWith(
      interviewAt: at,
      interviewMinutes: minutes,
      interviewPlace: place,
      interviewPeople: people,
      stage: DossierStage.interview,
    );
    _events.removeWhere((event) => event.applicationId == applicationId);
    _events.add(
      CalendarEntry(
        id: 'event-$applicationId',
        title: previous.company,
        subtitle: 'Interview · $minutes min',
        date: dayOnly(at),
        startMinutes: at.hour * 60 + at.minute,
        durationMinutes: minutes,
        stage: DossierStage.interview,
        applicationId: applicationId,
        place: place,
      ),
    );
    notifyListeners();
  }
}
