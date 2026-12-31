/// One server-defined animation preset for the „Rozhýbat" round.
///
/// The catalog lives on the video server (`video-stack/scenes/*.json`) so
/// prompts can be tuned without an app release — mirrors how LoRAs and
/// checkpoints are fetched rather than hard-coded. Only [id] is persisted on
/// the node; label/desc are display-only.
class VideoScene {
  final String id;
  final String label;
  final String desc;

  /// Number of 5 s segments (beats) the scene renders.
  final int beats;

  /// Clip length in seconds.
  final double seconds;

  /// Server's GPU-time estimate in minutes (queue not included).
  final int minutesEst;

  /// Whether the clip comes back with a generated soundtrack. Older servers
  /// omit the field, so the default is silent — the behaviour until now.
  final bool audio;

  const VideoScene({
    required this.id,
    required this.label,
    required this.desc,
    required this.beats,
    required this.seconds,
    required this.minutesEst,
    this.audio = false,
  });

  factory VideoScene.fromJson(Map<String, dynamic> json) => VideoScene(
        id: json['id'] as String,
        label: json['label'] as String,
        desc: json['desc'] as String? ?? '',
        beats: json['beats'] as int,
        seconds: (json['seconds'] as num).toDouble(),
        minutesEst: json['minutes_est'] as int,
        audio: json['audio'] as bool? ?? false,
      );
}

/// What the video server allows for „Rozhýbat promptem" — animating the image
/// with the user's own motion description instead of a scene. Absent on
/// servers that predate it (the option then stays hidden).
class VideoCustomSpec {
  /// Longest clip in 5 s segments.
  final int maxBeats;
  final int maxPrompt;
  final double secondsPerBeat;
  final int minutesPerBeat;

  const VideoCustomSpec({
    this.maxBeats = 3,
    this.maxPrompt = 500,
    this.secondsPerBeat = 5,
    this.minutesPerBeat = 3,
  });

  factory VideoCustomSpec.fromJson(Map<String, dynamic> json) =>
      VideoCustomSpec(
        maxBeats: (json['max_beats'] as num?)?.toInt() ?? 1,
        maxPrompt: (json['max_prompt'] as num?)?.toInt() ?? 500,
        secondsPerBeat: (json['seconds_per_beat'] as num?)?.toDouble() ?? 5,
        minutesPerBeat: (json['minutes_per_beat'] as num?)?.toInt() ?? 3,
      );
}

/// `GET /v1/video/scenes`: the presets and, on newer servers, the custom
/// prompt and the drive-by-video limits.
class VideoCatalog {
  final List<VideoScene> scenes;
  final VideoCustomSpec? custom;
  final VideoDriveSpec? drive;

  const VideoCatalog({required this.scenes, this.custom, this.drive});
}

/// What the video server allows for „Podle videa" — the figure in the image
/// moves like the person in the user's own clip. Absent on servers that
/// predate it (the option then stays hidden).
class VideoDriveSpec {
  /// Shortest and longest section of the clip that becomes the animation.
  final double minSeconds;
  final double maxSeconds;

  /// Upload limit (the Cloudflare tunnel caps a request body at 100 MB).
  final int maxUploadMb;

  /// Longest source clip the server accepts at all.
  final double maxSourceSeconds;

  /// Estimate: fixed part (reading the motion) plus minutes per 5 s of clip.
  final int minutesBase;
  final int minutesPer5s;

  /// Whether the clip's own sound can be kept.
  final bool audio;

  const VideoDriveSpec({
    this.minSeconds = 2,
    this.maxSeconds = 10,
    this.maxUploadMb = 90,
    this.maxSourceSeconds = 120,
    this.minutesBase = 2,
    this.minutesPer5s = 4,
    this.audio = true,
  });

  factory VideoDriveSpec.fromJson(Map<String, dynamic> json) => VideoDriveSpec(
        minSeconds: (json['min_seconds'] as num?)?.toDouble() ?? 2,
        maxSeconds: (json['max_seconds'] as num?)?.toDouble() ?? 10,
        maxUploadMb: (json['max_upload_mb'] as num?)?.toInt() ?? 90,
        maxSourceSeconds:
            (json['max_source_seconds'] as num?)?.toDouble() ?? 120,
        minutesBase: (json['minutes_base'] as num?)?.toInt() ?? 2,
        minutesPer5s: (json['minutes_per_5s'] as num?)?.toInt() ?? 4,
        audio: json['audio'] as bool? ?? true,
      );

  /// Rough GPU minutes for a [seconds] long section (queue not included).
  int minutesFor(double seconds) =>
      minutesBase + (minutesPer5s * seconds / 5).ceil();
}
