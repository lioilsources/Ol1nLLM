import 'dart:io';
import 'dart:typed_data';

import 'package:uuid/uuid.dart';

const _uuid = Uuid();

/// Lifecycle of a single generation round.
enum GenStatus { generating, ready, error }

/// One produced image stored as a PNG file on disk.
///
/// Keeping full PNG bytes inside the Hive session box caused OOM when reading
/// back large multi-session blobs. The box now stores only the file name.
///
/// We store the *relative* file name, not an absolute path: on iOS the app's
/// data-container prefix (`…/Containers/Data/Application/<UUID>/…`) changes on
/// every reinstall and on device restore/migration, so persisting an absolute
/// path would make the whole history point at a dead container after the next
/// launch. The absolute path is rebuilt at runtime against [baseDir].
class GenImage {
  /// Absolute path of the `image_studio` directory for the *current* launch.
  /// Set once at startup from getApplicationSupportDirectory() before any
  /// loaded image is rendered (see ImageStudioNotifier._init).
  static late String baseDir;

  final String id;

  /// Relative file name, e.g. `<uuid>.png`.
  final String fileName;
  Uint8List? _bytes;

  GenImage({required this.id, required this.fileName});

  /// Absolute path to the PNG for the current launch.
  String get filePath => '$baseDir/$fileName';

  /// PNG bytes, read from [filePath] and cached for the lifetime of this
  /// instance so repeated accesses (e.g. Gal save) skip the disk read.
  Uint8List get bytes => _bytes ??= File(filePath).readAsBytesSync();

  /// Write [bytes] to [dir] as `<uuid>.png` and return a [GenImage] pointing
  /// to the new file. The bytes are cached so the first [bytes] call is free.
  static Future<GenImage> save(Uint8List bytes, Directory dir) async {
    final id = _uuid.v4();
    final fileName = '$id.png';
    final file = File('${dir.path}/$fileName');
    await file.writeAsBytes(bytes, flush: true);
    return GenImage(id: id, fileName: fileName).._bytes = bytes;
  }

  Map<String, dynamic> toJson() => {'id': id, 'fileName': fileName};

  factory GenImage.fromJson(Map<String, dynamic> json) {
    // Backward compat: legacy boxes stored an absolute 'filePath'. Derive the
    // relative name from its basename so old sessions self-heal on the same
    // install (where the files still exist).
    final fileName =
        (json['fileName'] as String?) ??
        (json['filePath'] as String).split('/').last;
    return GenImage(id: json['id'] as String, fileName: fileName);
  }
}

/// One round in the refinement tree.
///
/// A root node ([parentId] == null) is a FLUX text→image generation. A child
/// node is a Qwen-Image-Edit of [sourceImageId] (an image in the parent),
/// using [prompt] as the edit instruction. Each node holds up to four
/// candidate images.
class GenNode {
  final String id;
  final String? parentId;

  /// Id of the image in the parent node chosen as the edit base (null = root).
  final String? sourceImageId;

  /// text→image prompt for a root, or the edit instruction for a child.
  final String prompt;

  final GenStatus status;
  final List<GenImage> images;
  final String? error;

  /// Live generation progress in 0..1 while [status] == generating, or null
  /// when the backend can't report a fraction yet (indeterminate).
  final double? progress;

  /// Short human-readable progress label (queue position, step, download…).
  final String? progressLabel;

  /// Server-assigned job id emitted by [GenSubmitted]. Persisted so the
  /// provider can call [ImageBackend.follow] after an app suspension/restart.
  final String? jobId;

  /// Relative file name of the inpaint mask PNG (same directory scheme as
  /// [GenImage.fileName]; white = repainted area). Non-null marks this node
  /// as an inpaint round: retry re-sends the mask and prompt chaining is
  /// skipped. Nullable — nodes written before this existed stay valid.
  final String? maskFileName;

  /// Relative file name of the inpaint reference PNG (IPAdapter appearance
  /// donor), or null for text-only inpaint. Only set when [maskFileName] is.
  final String? refFileName;

  /// True when [refFileName] ran in face-identity mode (PuLID) — retry must
  /// replay the same mode. Persisted only when true.
  final bool refIsFace;

  /// True for a 3D mesh round (img2print/Trellis2): [glbFileName] /
  /// [stlFileName] hold the results instead of [images], and resume must go
  /// through [ComfyUIService.followMesh]. Persisted only when true.
  final bool is3D;

  /// True for a repose round: a fresh txt2img render of [prompt] whose pose
  /// is pinned to [sourceImageId] via a depth ControlNet. The prompt is never
  /// chained with ancestors, retry goes through [ImageStudioNotifier.repose]
  /// and resume through [ComfyUIService.follow] regardless of the selected
  /// model. Persisted only when true.
  final bool isRepose;

  /// Relative file names of the mesh results (same directory scheme as
  /// [GenImage.fileName]): GLB for the in-app 360° viewer, STL for print.
  final String? glbFileName;
  final String? stlFileName;

  /// True for an animation round („Rozhýbat"): the source image was turned
  /// into a short clip by the video server; [videoFileName] holds the mp4
  /// instead of [images], [sceneId] the server preset, and resume goes
  /// through [VideoService.follow]. Persisted only when true.
  final bool isVideo;
  final String? sceneId;

  /// Animation from the user's own motion prompt („Rozhýbat promptem")
  /// instead of a scene: [sceneId] is null, [prompt] holds the user's text
  /// and this the clip length in 5 s segments. Persisted only when set.
  final int? videoBeats;

  /// Relative file name of the mp4 result (same directory scheme as
  /// [GenImage.fileName]).
  final String? videoFileName;

  /// Animation driven by the user's own video („Podle videa"): [sceneId] and
  /// [videoBeats] are null and the figure moves like the person in the clip.
  /// [driveFileName] is the local copy of the clip (relative, named by its
  /// SHA-256 so the same video is stored once), [driveId] that SHA-256 — the
  /// server's id for the upload. [driveStart]/[driveSeconds] pick the section
  /// of the clip, [driveAudio] keeps its sound. Persisted only when set.
  final String? driveFileName;
  final String? driveId;
  final double? driveStart;
  final double? driveSeconds;
  final bool driveAudio;

  /// Whether this node animates by the user's video („Podle videa").
  bool get isDrive => isVideo && driveId != null;

  /// True for a dancing-figure round („Tančící figurka"): UGCFactory turned
  /// the source image into a rigged 3D figure; [glbFileName] holds the GLB
  /// (no STL), [clipIds] the dances it knows — the names of its glTF
  /// animations — and resume goes through [FigureService.follow]. Persisted
  /// only when true.
  final bool isFigure;

  /// Server id of the figure (UGCFactory character). Unlike [jobId] it stays
  /// after completion, so the finished figure can be fetched again.
  final String? figureId;

  /// Dances inside the figure's GLB, in timeline order. Empty on other nodes.
  final List<String> clipIds;

  // ── Generation metadata (nullable — nodes written before this existed
  //    stay valid; NIM models leave preset-derived fields null because their
  //    values are service constants recoverable from [modelId]) ──
  /// [ImageModelSpec.id] this node was actually generated with. Session-level
  /// modelId only reflects the *latest* choice, so it's snapshotted here.
  final String? modelId;
  final String? loraName;

  /// Style preset appended to [prompt] (see [kStylePresets]). Only the id is
  /// stored — the block text is derivable, like [poseId].
  final String? styleId;

  /// Hairstyle of a Kadeřník round (see [kHairstyles]): an inpaint whose mask
  /// was built from face parsing, not drawn. Only the id is stored — the prompt
  /// is derivable from it, like [styleId]. Null on every other node.
  final String? hairstyleId;

  /// The positive prompt that actually reached the backend — after the
  /// img2img chain, the style block and, on a model that reads Danbooru tags,
  /// translation. [prompt] keeps the user's own words so the intent is never
  /// lost; this keeps what was sent, so the FINETUNE gallery rates the picture
  /// against its real input. Null on nodes older than this field.
  final String? promptSent;

  /// `alias@version` of the gallery translator that produced [promptSent];
  /// null when the user's words went out as written (a prose model, or the
  /// translator was unreachable and the round failed open). The gallery's
  /// eval groups on it, so "does translation help" is a measured question.
  final String? translator;

  /// Strength [loraName] was applied with (model + clip). Recorded only when
  /// a LoRA actually applies — the effect isn't reproducible from the name
  /// alone, and the strength is adjustable (including negative) since v1.4.0.
  final double? loraStrength;
  final String? poseId;

  /// Face-identity transfer that actually ran on this round
  /// (`instantid` / `faceid` / `both`, the [FaceIdentity] name), or null
  /// when off or where it could not apply (no depth reference: txt2img, a
  /// template pose, inpaint, NIM backends). Recorded the way [loraStrength]
  /// is — only when it had an effect — so the snapshot never claims a face
  /// that wasn't read.
  final String? faceIdentity;

  /// Base RNG seed passed to the backend. ComfyUI batches share one seed
  /// (variants differ by batch index); NIM sends seed+i for request i.
  final int? seed;
  final String? negativePrompt;

  /// Score-tag/style prefix prepended to [prompt] at generation time.
  /// Effective positive prompt = '$positivePrefix, $prompt'.
  final String? positivePrefix;
  final int? width;
  final int? height;
  final int? steps;
  final double? cfg;
  final double? denoise;
  final String? samplerName;
  final String? scheduler;
  final DateTime? createdAt;

  /// 'upload' for user-photo roots (never training outputs), null/'generated'
  /// for model outputs. Only persisted when 'upload'.
  final String? origin;

  const GenNode({
    required this.id,
    required this.parentId,
    required this.sourceImageId,
    required this.prompt,
    required this.status,
    this.images = const [],
    this.error,
    this.progress,
    this.progressLabel,
    this.jobId,
    this.maskFileName,
    this.refFileName,
    this.refIsFace = false,
    this.is3D = false,
    this.isRepose = false,
    this.glbFileName,
    this.stlFileName,
    this.isVideo = false,
    this.sceneId,
    this.videoBeats,
    this.videoFileName,
    this.driveFileName,
    this.driveId,
    this.driveStart,
    this.driveSeconds,
    this.driveAudio = false,
    this.isFigure = false,
    this.figureId,
    this.clipIds = const [],
    this.modelId,
    this.loraName,
    this.loraStrength,
    this.styleId,
    this.hairstyleId,
    this.promptSent,
    this.translator,
    this.poseId,
    this.faceIdentity,
    this.seed,
    this.negativePrompt,
    this.positivePrefix,
    this.width,
    this.height,
    this.steps,
    this.cfg,
    this.denoise,
    this.samplerName,
    this.scheduler,
    this.createdAt,
    this.origin,
  });

  bool get isRoot => parentId == null;

  factory GenNode.create({
    String? id,
    String? parentId,
    String? sourceImageId,
    required String prompt,
    String? maskFileName,
    String? refFileName,
    bool refIsFace = false,
    bool is3D = false,
    bool isRepose = false,
    bool isVideo = false,
    String? sceneId,
    int? videoBeats,
    String? driveFileName,
    String? driveId,
    double? driveStart,
    double? driveSeconds,
    bool driveAudio = false,
    bool isFigure = false,
    String? modelId,
    String? loraName,
    double? loraStrength,
    String? styleId,
    String? hairstyleId,
    String? promptSent,
    String? translator,
    String? poseId,
    String? faceIdentity,
    int? seed,
    String? negativePrompt,
    String? positivePrefix,
    int? width,
    int? height,
    int? steps,
    double? cfg,
    double? denoise,
    String? samplerName,
    String? scheduler,
    String? origin,
  }) => GenNode(
    id: id ?? _uuid.v4(),
    parentId: parentId,
    sourceImageId: sourceImageId,
    prompt: prompt,
    status: GenStatus.generating,
    maskFileName: maskFileName,
    refFileName: refFileName,
    refIsFace: refIsFace,
    is3D: is3D,
    isRepose: isRepose,
    isVideo: isVideo,
    sceneId: sceneId,
    videoBeats: videoBeats,
    driveFileName: driveFileName,
    driveId: driveId,
    driveStart: driveStart,
    driveSeconds: driveSeconds,
    driveAudio: driveAudio,
    isFigure: isFigure,
    modelId: modelId,
    loraName: loraName,
    loraStrength: loraStrength,
    styleId: styleId,
    hairstyleId: hairstyleId,
    promptSent: promptSent,
    translator: translator,
    poseId: poseId,
    faceIdentity: faceIdentity,
    seed: seed,
    negativePrompt: negativePrompt,
    positivePrefix: positivePrefix,
    width: width,
    height: height,
    steps: steps,
    cfg: cfg,
    denoise: denoise,
    samplerName: samplerName,
    scheduler: scheduler,
    createdAt: DateTime.now(),
    origin: origin,
  );

  Map<String, dynamic> toJson() => {
    'id': id,
    if (parentId != null) 'parentId': parentId,
    if (sourceImageId != null) 'sourceImageId': sourceImageId,
    'prompt': prompt,
    'status': status.name,
    'images': images.map((i) => i.toJson()).toList(),
    if (error != null) 'error': error,
    if (jobId != null) 'jobId': jobId,
    if (maskFileName != null) 'maskFileName': maskFileName,
    if (refFileName != null) 'refFileName': refFileName,
    if (refIsFace) 'refIsFace': true,
    if (is3D) 'is3D': true,
    if (isRepose) 'isRepose': true,
    if (glbFileName != null) 'glbFileName': glbFileName,
    if (stlFileName != null) 'stlFileName': stlFileName,
    if (isVideo) 'isVideo': true,
    if (sceneId != null) 'sceneId': sceneId,
    if (videoBeats != null) 'videoBeats': videoBeats,
    if (videoFileName != null) 'videoFileName': videoFileName,
    if (driveFileName != null) 'driveFileName': driveFileName,
    if (driveId != null) 'driveId': driveId,
    if (driveStart != null) 'driveStart': driveStart,
    if (driveSeconds != null) 'driveSeconds': driveSeconds,
    if (driveAudio) 'driveAudio': true,
    if (isFigure) 'isFigure': true,
    if (figureId != null) 'figureId': figureId,
    if (clipIds.isNotEmpty) 'clipIds': clipIds,
    if (modelId != null) 'modelId': modelId,
    if (loraName != null) 'loraName': loraName,
    if (loraStrength != null) 'loraStrength': loraStrength,
    if (styleId != null) 'styleId': styleId,
    if (hairstyleId != null) 'hairstyleId': hairstyleId,
    if (promptSent != null) 'promptSent': promptSent,
    if (translator != null) 'translator': translator,
    if (poseId != null) 'poseId': poseId,
    if (faceIdentity != null) 'faceIdentity': faceIdentity,
    if (seed != null) 'seed': seed,
    if (negativePrompt != null) 'negativePrompt': negativePrompt,
    if (positivePrefix != null) 'positivePrefix': positivePrefix,
    if (width != null) 'width': width,
    if (height != null) 'height': height,
    if (steps != null) 'steps': steps,
    if (cfg != null) 'cfg': cfg,
    if (denoise != null) 'denoise': denoise,
    if (samplerName != null) 'samplerName': samplerName,
    if (scheduler != null) 'scheduler': scheduler,
    if (createdAt != null) 'createdAt': createdAt!.toIso8601String(),
    if (origin == 'upload') 'origin': origin,
  };

  factory GenNode.fromJson(Map<String, dynamic> json) {
    var status = GenStatus.values.byName(json['status'] as String);
    final jobId = json['jobId'] as String?;
    // Keep generating status only when a jobId is present — the provider
    // will call follow() to re-attach. Without jobId there's no way to resume.
    if (status == GenStatus.generating && jobId == null) {
      status = GenStatus.error;
    }
    return GenNode(
      id: json['id'] as String,
      parentId: json['parentId'] as String?,
      sourceImageId: json['sourceImageId'] as String?,
      prompt: json['prompt'] as String,
      status: status,
      images: (json['images'] as List)
          .map((e) => GenImage.fromJson(e as Map<String, dynamic>))
          .toList(),
      error: status == GenStatus.error
          ? (json['error'] as String? ?? 'Generování přerušeno')
          : null,
      jobId: jobId,
      maskFileName: json['maskFileName'] as String?,
      refFileName: json['refFileName'] as String?,
      refIsFace: json['refIsFace'] as bool? ?? false,
      is3D: json['is3D'] as bool? ?? false,
      isRepose: json['isRepose'] as bool? ?? false,
      glbFileName: json['glbFileName'] as String?,
      stlFileName: json['stlFileName'] as String?,
      isVideo: json['isVideo'] as bool? ?? false,
      sceneId: json['sceneId'] as String?,
      videoBeats: (json['videoBeats'] as num?)?.toInt(),
      videoFileName: json['videoFileName'] as String?,
      driveFileName: json['driveFileName'] as String?,
      driveId: json['driveId'] as String?,
      driveStart: (json['driveStart'] as num?)?.toDouble(),
      driveSeconds: (json['driveSeconds'] as num?)?.toDouble(),
      driveAudio: json['driveAudio'] as bool? ?? false,
      isFigure: json['isFigure'] as bool? ?? false,
      figureId: json['figureId'] as String?,
      clipIds: (json['clipIds'] as List?)?.cast<String>() ?? const [],
      modelId: json['modelId'] as String?,
      loraName: json['loraName'] as String?,
      loraStrength: (json['loraStrength'] as num?)?.toDouble(),
      styleId: json['styleId'] as String?,
      hairstyleId: json['hairstyleId'] as String?,
      promptSent: json['promptSent'] as String?,
      translator: json['translator'] as String?,
      poseId: json['poseId'] as String?,
      faceIdentity: json['faceIdentity'] as String?,
      seed: json['seed'] as int?,
      negativePrompt: json['negativePrompt'] as String?,
      positivePrefix: json['positivePrefix'] as String?,
      width: json['width'] as int?,
      height: json['height'] as int?,
      steps: json['steps'] as int?,
      cfg: (json['cfg'] as num?)?.toDouble(),
      denoise: (json['denoise'] as num?)?.toDouble(),
      samplerName: json['samplerName'] as String?,
      scheduler: json['scheduler'] as String?,
      createdAt: json['createdAt'] == null
          ? null
          : DateTime.tryParse(json['createdAt'] as String),
      origin: json['origin'] as String?,
    );
  }

  GenNode copyWith({
    GenStatus? status,
    List<GenImage>? images,
    String? glbFileName,
    String? stlFileName,
    String? videoFileName,
    String? driveId,
    String? driveFileName,
    String? figureId,
    List<String>? clipIds,
    String? error,
    bool clearError = false,
    double? progress,
    String? progressLabel,
    bool clearProgress = false,
    String? jobId,
    bool clearJobId = false,
    String? promptSent,
    String? translator,
    bool clearTranslator = false,
  }) => GenNode(
    id: id,
    parentId: parentId,
    sourceImageId: sourceImageId,
    prompt: prompt,
    status: status ?? this.status,
    images: images ?? this.images,
    error: clearError ? null : (error ?? this.error),
    // clearProgress only resets the numeric fraction (→ indeterminate);
    // the label follows its own argument so a queued/indeterminate state
    // can still carry text like "Ve frontě…".
    progress: clearProgress ? null : (progress ?? this.progress),
    progressLabel: progressLabel ?? this.progressLabel,
    jobId: clearJobId ? null : (jobId ?? this.jobId),
    maskFileName: maskFileName,
    refFileName: refFileName,
    refIsFace: refIsFace,
    is3D: is3D,
    isRepose: isRepose,
    glbFileName: glbFileName ?? this.glbFileName,
    stlFileName: stlFileName ?? this.stlFileName,
    isVideo: isVideo,
    sceneId: sceneId,
    videoBeats: videoBeats,
    videoFileName: videoFileName ?? this.videoFileName,
    driveFileName: driveFileName ?? this.driveFileName,
    driveId: driveId ?? this.driveId,
    driveStart: driveStart,
    driveSeconds: driveSeconds,
    driveAudio: driveAudio,
    isFigure: isFigure,
    figureId: figureId ?? this.figureId,
    clipIds: clipIds ?? this.clipIds,
    modelId: modelId,
    loraName: loraName,
    loraStrength: loraStrength,
    styleId: styleId,
    hairstyleId: hairstyleId,
    promptSent: promptSent ?? this.promptSent,
    translator: clearTranslator ? null : (translator ?? this.translator),
    poseId: poseId,
    faceIdentity: faceIdentity,
    seed: seed,
    negativePrompt: negativePrompt,
    positivePrefix: positivePrefix,
    width: width,
    height: height,
    steps: steps,
    cfg: cfg,
    denoise: denoise,
    samplerName: samplerName,
    scheduler: scheduler,
    createdAt: createdAt,
    origin: origin,
  );
}
