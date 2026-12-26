part of 'live_api.dart';

extension WorkspaceApi on LiveApi {
  Future<void> trackApplication(
    Device device,
    String profile,
    Json fields,
    String key,
  ) async {
    final result = await _request(
      'POST',
      'applications',
      device: device,
      headers: {'Idempotency-Key': key},
      body: {...fields, 'profileId': profile},
      expectedStatuses: {200, 201},
    );
    _application(result, profile);
  }

  Future<Json> readWorkspace(
    Device device,
    String profile,
    String area, {
    String application = '',
    String query = '',
  }) async {
    final data = await _request(
      'GET',
      'workspace',
      device: device,
      query: {
        'profileId': profile,
        'area': area,
        if (application.isNotEmpty) 'applicationId': application,
        if (query.isNotEmpty) 'q': query,
      },
      expectedStatuses: {200},
    );
    const invalid = FormatException('Unexpected workspace data.');
    if (data['profileId'] != profile ||
        data['applicationId'] != application ||
        data['area'] != area ||
        data['revision'] is! String ||
        !RegExp(r'^[0-9a-f]{64}$').hasMatch(data['revision'] as String)) {
      throw invalid;
    }
    void rows(
      String key,
      String strings, {
      String flags = '',
      String numbers = '',
    }) {
      final items = data[key];
      if (items is! List || items.length > 5000) throw invalid;
      final seen = <String>{};
      for (final item in items) {
        if (item is! Json ||
            item['id'] is! String ||
            (item['id'] as String).isEmpty ||
            !seen.add(
              area == 'jump'
                  ? '${item['group']}:${item['id']}'
                  : item['id'] as String,
            )) {
          throw invalid;
        }
        for (final k in strings.split(' ')) {
          if (item[k] is! String) throw invalid;
        }
        for (final k in flags.split(' ')) {
          if (k.isNotEmpty && item[k] is! bool) throw invalid;
        }
        for (final k in numbers.split(' ')) {
          if (k.isNotEmpty && item[k] is! int) throw invalid;
        }
      }
    }

    switch (area) {
      case 'facts':
        rows('items', 'text', numbers: 'sort');
      case 'gap':
        rows('items', 'company role');
      case 'startups':
        rows('items', 'company summary status notes');
      case 'applications':
        rows(
          'items',
          'company title role status undoStatus',
          flags: 'archived',
        );
      case 'postings':
        rows(
          'items',
          'title company place source reason',
          flags: 'saved seen archived dismissed',
          numbers: 'merged',
        );
        rows('searches', 'keywords');
        for (final item in (data['items'] as List).cast<Json>()) {
          for (final field in ['sources', 'finds']) {
            final list = item[field];
            if (list != null &&
                (list is! List || list.any((v) => v is! String))) {
              throw invalid;
            }
          }
          for (final field in [
            'currency',
            'postedAt',
            'savedAt',
            'dismissedAt',
          ]) {
            if (item[field] != null && item[field] is! String) throw invalid;
          }
          final ranks = item['findOrder'];
          if (ranks != null &&
              (ranks is! List ||
                  ranks.any((v) => v is! int) ||
                  ranks.length != (item['finds'] as List?)?.length)) {
            throw invalid;
          }
          if (item['pay'] != null && item['pay'] is! int) throw invalid;
          for (final fit in [item, item['bestFit']]) {
            if (fit == null) continue;
            if (fit is! Json) throw invalid;
            for (final field in ['covered', 'missing', 'total', 'estimate']) {
              if (fit[field] != null && fit[field] is! int) throw invalid;
            }
          }
        }
      case 'preferences':
        if (data['days'] is! int ||
            data['period'] is! String ||
            data['accepted'] is! bool ||
            data['note'] is! String ||
            data['hidden'] is! bool ||
            data['employers'] is! List ||
            (data['employers'] as List).any((v) => v is! String)) {
          throw invalid;
        }
      case 'agent':
        rows('profiles', 'name');
        for (final profile in (data['profiles'] as List).cast<Json>()) {
          final defaults = profile['defaults'];
          if (defaults == null) continue;
          if (defaults is! Json ||
              defaults['place'] is! String ||
              defaults['country'] is! String ||
              defaults['remoteOnly'] is! bool ||
              !const {
                null,
                10,
                25,
                50,
                100,
                200,
              }.contains(defaults['radiusKm'])) {
            throw invalid;
          }
          const levels = {'any', 'intern', 'junior', 'mid', 'senior', 'lead'};
          if (!levels.contains(defaults['experience']) ||
              defaults.containsKey('experienceTo') &&
                  !levels.contains(defaults['experienceTo'])) {
            throw invalid;
          }
        }
        rows('items', 'name', flags: 'enabled allProfiles');
        final settings = data['settings'];
        if (settings is! Json ||
            settings['enabled'] is! bool ||
            settings['autoDraft'] is! bool ||
            settings['hour'] is! int ||
            settings['maxScores'] is! int ||
            settings['maxDrafts'] is! int ||
            !const {
              'any',
              'half',
              'two-thirds',
              'all',
            }.contains(settings['covers'])) {
          throw invalid;
        }
        for (final item in (data['items'] as List).cast<Json>()) {
          if (item['query'] is! Json ||
              (item['profileId'] != null && item['profileId'] is! String)) {
            throw invalid;
          }
          final query = item['query'] as Json;
          for (final key in [
            'keywords',
            'place',
            'country',
            'experience',
            'experienceTo',
            'postedWithin',
          ]) {
            if (query[key] != null && query[key] is! String) throw invalid;
          }
          for (final key in [
            'remoteOnly',
            'payReach',
            'payNeedsSalary',
            'payNeedsCurrency',
          ]) {
            if (query[key] != null && query[key] is! bool) throw invalid;
          }
          for (final key in ['radiusKm', 'payMin']) {
            if (query[key] != null && query[key] is! int) throw invalid;
          }
        }
      case 'jump':
        rows('items', 'label group');
        for (final item in (data['items'] as List).cast<Json>()) {
          switch (item['group']) {
            case 'Profiles':
              break;
            case 'Applications':
            case 'Recent applications':
              if (item['archived'] is! bool ||
                  const {'.', '..'}.contains(item['id']) ||
                  (item['id'] as String).contains(RegExp(r'[/\\]'))) {
                throw invalid;
              }
            case 'Positions':
              if (item['source'] is! String ||
                  item['externalId'] is! String ||
                  item['saved'] is! bool) {
                throw invalid;
              }
            default:
              throw invalid;
          }
        }
      default:
        throw invalid;
    }
    return data;
  }

  Future<void> writeWorkspace(
    Device device,
    String profile,
    String area,
    String application,
    Json body,
    String key,
  ) async {
    final result = await _request(
      'POST',
      'workspace',
      device: device,
      query: {
        'profileId': profile,
        'area': area,
        if (application.isNotEmpty) 'applicationId': application,
      },
      headers: {'Idempotency-Key': key},
      body: body,
      expectedStatuses: {200},
    );
    _expectProjectionFields(result, const {'ok'});
    if (result['ok'] != true) {
      throw const FormatException('Unconfirmed change.');
    }
  }
}
