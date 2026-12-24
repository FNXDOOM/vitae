class Position {
  Position.fromJson(Map<String, dynamic> row)
    : id = row['id'] as String,
      revision = row['revision'] as String,
      title = row['title'] as String,
      company = row['company'] as String,
      location = row['location'] as String,
      source = row['source'] as String,
      salary = row['salary'] as String,
      description = row['description'] as String,
      complete = row['complete'] as bool,
      url = row['url'] as String,
      remote = row['remote'] as bool?,
      score = row['score'] as int?,
      postedAt = row['postedAt'] == null
          ? null
          : DateTime.parse(row['postedAt'] as String).toLocal() {
    if (id.isEmpty ||
        !DateTime.parse(revision).isUtc ||
        (score != null && (score! < 0 || score! > 100))) {
      throw const FormatException('Invalid posting.');
    }
  }
  final String id,
      revision,
      title,
      company,
      location,
      source,
      salary,
      description,
      url;
  final bool complete;
  final bool? remote;
  final int? score;
  final DateTime? postedAt;
}

typedef PositionPage = ({List<Position> items, String? next});
