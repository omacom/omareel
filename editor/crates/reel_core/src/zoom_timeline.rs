//! Automatic zooms and the zoom target over time (`ZoomTimeline`).

use crate::compat::cpp;
use crate::compat::geometry::PointF;
use crate::compat::qjson::{Object, Value};
use crate::cursor_path::CursorSample;
use crate::project::{ZoomKeyframe, ZoomSegment, ZoomStyle};

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct ZoomFrame {
    pub scale: f64,
    pub center: PointF,
}

impl Default for ZoomFrame {
    fn default() -> ZoomFrame {
        ZoomFrame { scale: 1.0, center: PointF::new(0.5, 0.5) }
    }
}

/// One press in video pixels and take time, used to build click zooms.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct ZoomClick {
    pub time: f64,
    pub x: f64,
    pub y: f64,
}

// Timing from the recorder's click camera: zoom in starts before the press,
// reaches the depth on it, holds through the click cluster, then eases back.
const CLUSTER_GAP_SECS: f64 = 2.5;
const CLUSTER_RADIUS_PX: f64 = 350.0;
const ZOOM_IN_SECS: f64 = 0.6;
const SPRING_MOVE_SECS: f64 = 1.2;
const HOLD_AFTER_LAST_SECS: f64 = 0.9;
const EASE_MIN_SECS: f64 = 0.5;
const REST_BETWEEN_BLOCKS_SECS: f64 = 0.2;
const PAN_SECS: f64 = 0.45;
const PAN_DEADBAND: f64 = 0.12;
const SPRING_EASE_HALF_LIFE: f64 = 0.11;
const SPRING_EASE_MAX_FACTOR: f64 = 12.0;

#[derive(Clone, Copy)]
struct CameraFrame {
    t: f64,
    zoom: f64,
    x: f64,
    y: f64,
}

fn clamp_camera_center(x: f64, y: f64, zoom: f64, width: f64, height: f64) -> PointF {
    let level = cpp::max(zoom, 1.0);
    let half_w = width / (2.0 * level);
    let half_h = height / (2.0 * level);
    PointF::new(cpp::clamp(x, half_w, width - half_w), cpp::clamp(y, half_h, height - half_h))
}

fn transition_secs(gap: f64) -> f64 {
    cpp::clamp((gap - REST_BETWEEN_BLOCKS_SECS) / 2.0, EASE_MIN_SECS, SPRING_MOVE_SECS)
}

fn smoothstep(u: f64) -> f64 {
    let u = cpp::clamp(u, 0.0, 1.0);
    u * u * (3.0 - 2.0 * u)
}

fn spring_shape(span: f64) -> Option<(f64, f64, f64)> {
    if !span.is_finite() || span <= 0.0 {
        return None;
    }
    let factor = cpp::min(span * std::f64::consts::LN_2 / SPRING_EASE_HALF_LIFE, SPRING_EASE_MAX_FACTOR);
    if factor < 0.05 {
        return None;
    }
    let tail = (-factor).exp();
    let norm = 1.0 - (1.0 + factor) * tail;
    if !norm.is_finite() || norm < 1e-9 {
        return None;
    }
    let correction = factor * factor * tail / norm;
    Some((factor, norm, correction))
}

/// The recorder's spring-shaped progress through a timed zoom segment.
pub fn spring_ease(u: f64, span: f64) -> f64 {
    let u = cpp::clamp(u, 0.0, 1.0);
    if u <= 0.0 {
        return 0.0;
    }
    if u >= 1.0 {
        return 1.0;
    }
    let Some((factor, norm, correction)) = spring_shape(span) else {
        return smoothstep(u);
    };
    let x = factor * u;
    let base = (1.0 - (1.0 + x) * (-x).exp()) / norm;
    cpp::clamp(base + correction * u * u * (1.0 - u), 0.0, 1.0)
}

fn push_camera_frame(frames: &mut Vec<CameraFrame>, frame: CameraFrame) {
    if frames.last().is_some_and(|last| (last.t - frame.t).abs() < 1e-9) {
        return;
    }
    frames.push(frame);
}

struct ClickBlock {
    enter: f64,
    hold: f64,
    target: PointF,
}

/// Builds click zooms the way the recorder's camera did: presses cluster by
/// time and place, each cluster becomes a timed block (0.6 s zoom in before
/// the press, hold 0.9 s after the last press, ease back out), close blocks
/// share a zoomed group and pan between their click targets. Every segment
/// carries its camera keyframes so the editor plays the timed in/out curve.
pub fn generate_click_zooms(clicks: &[ZoomClick], width: f64, height: f64) -> Vec<ZoomSegment> {
    if !width.is_finite() || !height.is_finite() || width <= 0.0 || height <= 0.0 {
        return Vec::new();
    }
    const DEPTH: f64 = 2.0;
    let mut sorted: Vec<ZoomClick> = clicks
        .iter()
        .copied()
        .filter(|c| {
            c.time.is_finite()
                && c.x.is_finite()
                && c.y.is_finite()
                && c.time >= 0.0
                && c.x >= 0.0
                && c.x < width
                && c.y >= 0.0
                && c.y < height
        })
        .collect();
    sorted.sort_by(|a, b| a.time.partial_cmp(&b.time).unwrap_or(std::cmp::Ordering::Equal));
    if sorted.is_empty() {
        return Vec::new();
    }

    let mut clusters: Vec<Vec<ZoomClick>> = Vec::new();
    let mut centroid_x = 0.0;
    let mut centroid_y = 0.0;
    for click in sorted {
        let joins = clusters.last().and_then(|cluster| cluster.last()).is_some_and(|last| {
            click.time - last.time <= CLUSTER_GAP_SECS + 1e-9
                && (click.x - centroid_x).hypot(click.y - centroid_y) <= CLUSTER_RADIUS_PX + 1e-9
        });
        if joins {
            let cluster = clusters.last_mut().expect("a cluster exists");
            cluster.push(click);
            let count = cluster.len() as f64;
            centroid_x += (click.x - centroid_x) / count;
            centroid_y += (click.y - centroid_y) / count;
        } else {
            clusters.push(vec![click]);
            centroid_x = click.x;
            centroid_y = click.y;
        }
    }

    let blocks: Vec<ClickBlock> = clusters
        .iter()
        .map(|cluster| {
            let first = cluster[0];
            let last = cluster[cluster.len() - 1];
            let count = cluster.len() as f64;
            let target = PointF::new(
                cluster.iter().map(|click| click.x).sum::<f64>() / count,
                cluster.iter().map(|click| click.y).sum::<f64>() / count,
            );
            let enter = cpp::max(first.time, 0.0);
            ClickBlock { enter, hold: cpp::max(last.time + HOLD_AFTER_LAST_SECS, enter), target }
        })
        .collect();

    let mut groups: Vec<(usize, usize)> = Vec::new();
    let mut index = 0;
    while index < blocks.len() {
        let first = index;
        let mut last = index;
        while last + 1 < blocks.len()
            && blocks[last + 1].enter - blocks[last].hold <= 2.0 * EASE_MIN_SECS + 1e-9
        {
            last += 1;
        }
        groups.push((first, last));
        index = last + 1;
    }

    let centre = PointF::new(width / 2.0, height / 2.0);
    let deadband = width.min(height) / DEPTH * PAN_DEADBAND;
    let mut result = Vec::new();
    for (group_index, &(group_first, group_last)) in groups.iter().enumerate() {
        let first_block = &blocks[group_first];
        let entry = cpp::min(first_block.enter, ZOOM_IN_SECS);
        let exit = if group_index + 1 == groups.len() {
            SPRING_MOVE_SECS
        } else {
            let gap = blocks[groups[group_index + 1].0].enter - blocks[group_last].hold;
            transition_secs(gap)
        };
        let start = cpp::max(first_block.enter - entry, 0.0);
        let mut frames = Vec::new();
        push_camera_frame(&mut frames, CameraFrame { t: start, zoom: 1.0, x: centre.x, y: centre.y });
        let at = cpp::max(first_block.enter, start + 0.001);
        let mut current = clamp_camera_center(first_block.target.x, first_block.target.y, DEPTH, width, height);
        push_camera_frame(&mut frames, CameraFrame { t: at, zoom: DEPTH, x: current.x, y: current.y });
        let mut last_t = at;
        for block in &blocks[group_first + 1..=group_last] {
            let next_enter = cpp::max(block.enter, last_t + 0.001);
            let next = clamp_camera_center(block.target.x, block.target.y, DEPTH, width, height);
            if (next.x - current.x).hypot(next.y - current.y) > deadband {
                let pan_start = next_enter - PAN_SECS;
                if pan_start > last_t + 0.001 {
                    push_camera_frame(
                        &mut frames,
                        CameraFrame { t: pan_start, zoom: DEPTH, x: current.x, y: current.y },
                    );
                }
                push_camera_frame(&mut frames, CameraFrame { t: next_enter, zoom: DEPTH, x: next.x, y: next.y });
                current = next;
                last_t = next_enter;
            }
        }
        let final_block = &blocks[group_last];
        let hold = cpp::max(final_block.hold, last_t + 0.001);
        push_camera_frame(&mut frames, CameraFrame { t: hold, zoom: DEPTH, x: current.x, y: current.y });
        push_camera_frame(&mut frames, CameraFrame { t: hold + exit, zoom: 1.0, x: centre.x, y: centre.y });
        if frames.len() < 2 {
            continue;
        }
        let keyframes: Vec<ZoomKeyframe> = frames
            .iter()
            .map(|frame| ZoomKeyframe {
                t: frame.t,
                zoom: cpp::max(frame.zoom, 1.0),
                x: cpp::clamp(frame.x / width, 0.0, 1.0),
                y: cpp::clamp(frame.y / height, 0.0, 1.0),
            })
            .collect();
        let id = format!("z{}", result.len() + 1);
        result.push(ZoomSegment {
            id,
            start: frames[0].t,
            end: frames[frames.len() - 1].t,
            level: DEPTH,
            automatic_target: true,
            target: PointF::new(0.5, 0.5),
            baked: false,
            manual: false,
            keyframes,
        });
    }
    result
}

/// Zooms around clicks: each starts 0.3 s before a click and lasts 2.5 s after it, ending
/// at least 0.8 s before the end; clicks within 2.5 s of a zoom extend it.
pub fn generate(click_down_times: &[f64], duration: f64) -> Vec<ZoomSegment> {
    let mut clicks = click_down_times.to_vec();
    clicks.sort_by(|a, b| a.partial_cmp(b).unwrap_or(std::cmp::Ordering::Equal));
    let mut result: Vec<ZoomSegment> = Vec::new();
    for click in clicks {
        if duration <= 0.0 || click < 0.0 || click >= duration - 1.0 {
            continue;
        }
        let start = cpp::max(0.0, click - 0.3);
        let end = cpp::max(start, cpp::min(click + 2.5, duration - 0.8));
        match result.last_mut() {
            Some(last) if start - last.end <= 2.5 => last.end = cpp::max(last.end, end),
            _ => {
                let id = format!("z{}", result.len() + 1);
                result.push(ZoomSegment {
                    id,
                    start,
                    end,
                    level: 2.0,
                    automatic_target: true,
                    target: PointF::new(0.5, 0.5),
                    baked: false,
                    manual: false,
                    keyframes: Vec::new(),
                });
            }
        }
    }
    result
}

/// Keeps a zoom's centre far enough from the edges that the zoomed view stays inside.
pub fn clamp_center(center: PointF, level: f64) -> PointF {
    let half = 0.5 / cpp::max(1.0, level);
    PointF::new(cpp::clamp(center.x, half, 1.0 - half), cpp::clamp(center.y, half, 1.0 - half))
}

/// A manual segment's live camera trajectory, interpolated from the recorder's
/// keyframes. Returns `None` when the segment has no keyframes (for example
/// after the user edits its level or target).
fn manual_keyframe_at(segment: &ZoomSegment, time: f64) -> Option<ZoomFrame> {
    if !segment.manual || segment.keyframes.is_empty() {
        return None;
    }
    let frames = &segment.keyframes;
    let index = frames.partition_point(|frame| frame.t <= time);
    let (a, b, mix) = if index == 0 {
        (&frames[0], &frames[0], 0.0)
    } else if index >= frames.len() {
        let last = &frames[frames.len() - 1];
        (last, last, 0.0)
    } else {
        let a = &frames[index - 1];
        let b = &frames[index];
        let span = b.t - a.t;
        (a, b, if span > 0.0 { (time - a.t) / span } else { 0.0 })
    };
    let scale = cpp::max(1.0, a.zoom + (b.zoom - a.zoom) * mix);
    let x = a.x + (b.x - a.x) * mix;
    let y = a.y + (b.y - a.y) * mix;
    // The keyframes store the raw pointer centre; the compositor's rigid
    // camera applies its own edge clamp. Clamping here would shift the view
    // away from the recorded result whenever the pointer is near an edge.
    Some(ZoomFrame { scale, center: PointF::new(x, y) })
}

fn auto_keyframe_at(segment: &ZoomSegment, time: f64) -> Option<ZoomFrame> {
    if segment.manual || segment.keyframes.is_empty() {
        return None;
    }
    let frames = &segment.keyframes;
    let frame = |zoom: f64, x: f64, y: f64| {
        let scale = cpp::max(zoom, 1.0);
        ZoomFrame { scale, center: clamp_center(PointF::new(x, y), scale) }
    };
    if time <= frames[0].t {
        let first = frames[0];
        return Some(frame(first.zoom, first.x, first.y));
    }
    for pair in frames.windows(2) {
        let (a, b) = (pair[0], pair[1]);
        if time <= b.t {
            let span = b.t - a.t;
            let raw = if span > 0.0 { (time - a.t) / span } else { 0.0 };
            let smooth = spring_ease(raw, span);
            return Some(frame(
                a.zoom + (b.zoom - a.zoom) * smooth,
                a.x + (b.x - a.x) * smooth,
                a.y + (b.y - a.y) * smooth,
            ));
        }
    }
    let last = frames[frames.len() - 1];
    Some(frame(last.zoom, last.x, last.y))
}

fn active_keyframed(segments: &[ZoomSegment], time: f64) -> Option<&ZoomSegment> {
    let mut active: Option<&ZoomSegment> = None;
    for segment in segments {
        if segment.baked || segment.keyframes.is_empty() {
            continue;
        }
        if time >= segment.start && time <= segment.end && active.is_none_or(|a| segment.start > a.start) {
            active = Some(segment);
        }
    }
    active
}

/// The camera frame at `time` for any non-baked segment carrying keyframes:
/// manual traces interpolate linearly, generated click zooms use the timed
/// recorder curve. The motion track runs these targets through the project's
/// zoom spring, unless animations are set to cut.
pub fn keyframed_at(segments: &[ZoomSegment], time: f64) -> Option<ZoomFrame> {
    let segment = active_keyframed(segments, time)?;
    if segment.manual { manual_keyframe_at(segment, time) } else { auto_keyframe_at(segment, time) }
}

/// The generated (non-manual) keyframed frame at `time`, if one is active.
pub fn auto_keyframed_at(segments: &[ZoomSegment], time: f64) -> Option<ZoomFrame> {
    let segment = active_keyframed(segments, time)?;
    if segment.manual {
        return None;
    }
    auto_keyframe_at(segment, time)
}

/// The keyframed target when animations cut instead of gliding. Generated
/// click zooms hold each waypoint until the next arrives; a recorded manual
/// trace cuts straight to its zoom level and target and back out at its ends.
pub fn keyframed_cut_at(segments: &[ZoomSegment], time: f64) -> Option<ZoomFrame> {
    let segment = active_keyframed(segments, time)?;
    if segment.manual {
        return Some(ZoomFrame {
            scale: cpp::max(segment.level, 1.0),
            center: PointF::new(
                cpp::clamp(segment.target.x, 0.0, 1.0),
                cpp::clamp(segment.target.y, 0.0, 1.0),
            ),
        });
    }
    let frames = &segment.keyframes;
    let index = frames.partition_point(|frame| frame.t <= time);
    let frame = if index == 0 { frames.first()? } else { &frames[index - 1] };
    let scale = cpp::max(frame.zoom, 1.0);
    Some(ZoomFrame { scale, center: clamp_center(PointF::new(frame.x, frame.y), scale) })
}

/// The live manual frame at `time`, if a manual segment with keyframes covers
/// it. Callers use this to follow the recorder's camera directly instead of
/// running the keyframes through the editor's zoom spring again.
pub fn manual_at(segments: &[ZoomSegment], time: f64) -> Option<ZoomFrame> {
    let mut active: Option<&ZoomSegment> = None;
    for segment in segments {
        if segment.baked || !segment.manual || segment.keyframes.is_empty() {
            continue;
        }
        if time >= segment.start && time <= segment.end && active.is_none_or(|a| segment.start > a.start) {
            active = Some(segment);
        }
    }
    active.and_then(|segment| manual_keyframe_at(segment, time))
}

/// The zoom at `time`: the latest-starting segment covering it, aimed at a fixed target or
/// at the group of cursor positions the view can hold.
pub fn target_at(segments: &[ZoomSegment], samples: &[CursorSample], time: f64, _style: &ZoomStyle) -> ZoomFrame {
    let mut active: Option<&ZoomSegment> = None;
    for segment in segments {
        // A baked segment is already in screen.mp4: it marks a manual zoom for
        // the cursor, not something to apply again.
        if segment.baked {
            continue;
        }
        if time >= segment.start && time <= segment.end && active.is_none_or(|a| segment.start > a.start) {
            active = Some(segment);
        }
    }
    let Some(active) = active else { return ZoomFrame::default() };
    if !active.manual && !active.keyframes.is_empty() {
        if let Some(frame) = auto_keyframe_at(active, time) {
            return frame;
        }
    }
    if let Some(frame) = manual_keyframe_at(active, time) {
        return frame;
    }
    if !active.automatic_target {
        // The rigid stage offset clamps the view; clamping the target here
        // would apply the edge rule twice and move the chosen point.
        return ZoomFrame {
            scale: active.level,
            center: PointF::new(cpp::clamp(active.target.x, 0.0, 1.0), cpp::clamp(active.target.y, 0.0, 1.0)),
        };
    }

    let mut relevant: Vec<CursorSample> =
        samples.iter().filter(|s| s.time >= active.start && s.time <= active.end).copied().collect();
    if relevant.is_empty() && !samples.is_empty() {
        // std::lower_bound: the first sample at or after the segment's start.
        let it = samples.partition_point(|s| s.time < active.start);
        if it == 0 {
            relevant.push(samples[0]);
        } else if it == samples.len() {
            relevant.push(samples[samples.len() - 1]);
        } else if samples[it].time - active.start < active.start - samples[it - 1].time {
            relevant.push(samples[it]);
        } else {
            relevant.push(samples[it - 1]);
        }
    }
    // Follow the pointer itself, as the live manual camera does, instead of
    // centring on a bounding box of its movement. The edge clamp below is the
    // same one the rigid camera applies, so a click stays under the pointer
    // unless the crop reaches the frame edge.
    if relevant.is_empty() {
        return ZoomFrame { scale: active.level, center: PointF::new(0.5, 0.5) };
    }
    let index = relevant.partition_point(|sample| sample.time <= time);
    let center = if index == 0 {
        relevant[0].position
    } else if index == relevant.len() {
        relevant[index - 1].position
    } else {
        let a = relevant[index - 1];
        let b = relevant[index];
        let mix = if b.time > a.time {
            cpp::clamp((time - a.time) / (b.time - a.time), 0.0, 1.0)
        } else {
            0.0
        };
        a.position + (b.position - a.position) * mix
    };
    // Keep the raw pointer centre. The editor's rigid stage offset applies the
    // same edge clamp as the live manual camera, so centring here would clamp
    // twice and shift the target away from the pointer.
    ZoomFrame { scale: active.level, center: PointF::new(cpp::clamp(center.x, 0.0, 1.0), cpp::clamp(center.y, 0.0, 1.0)) }
}

/// `"auto"`, or the fixed target as `{"x", "y"}`.
pub fn target_to_json(segment: &ZoomSegment) -> Value {
    if segment.automatic_target {
        return Value::from("auto");
    }
    Value::Object(Object::from_iter([("x", segment.target.x), ("y", segment.target.y)]))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn fuzzy(a: f64, b: f64) -> bool {
        (a - b).abs() * 1e12 <= a.abs().min(b.abs())
    }

    fn sample(time: f64, x: f64, y: f64) -> CursorSample {
        CursorSample { time, position: PointF::new(x, y) }
    }

    fn zoom(start: f64, end: f64) -> ZoomSegment {
        ZoomSegment {
            id: "z".into(),
            start,
            end,
            level: 2.0,
            automatic_target: true,
            target: PointF::default(),
            baked: false,
            manual: false,
            keyframes: Vec::new(),
        }
    }

    #[test]
    fn generated_click_zoom_uses_the_recorder_timing() {
        let segments =
            generate_click_zooms(&[ZoomClick { time: 2.0, x: 960.0, y: 540.0 }], 1920.0, 1080.0);
        assert_eq!(segments.len(), 1);
        let zoom = &segments[0];
        assert!(fuzzy(zoom.start, 1.4));
        assert!(fuzzy(zoom.end, 4.1));
        assert_eq!(zoom.level, 2.0);
        assert!(zoom.automatic_target);
        assert_eq!(zoom.keyframes.len(), 4);
        assert!(fuzzy(zoom.keyframes[0].t, 1.4) && zoom.keyframes[0].zoom == 1.0);
        assert!(fuzzy(zoom.keyframes[1].t, 2.0) && zoom.keyframes[1].zoom == 2.0);
        assert!(fuzzy(zoom.keyframes[2].t, 2.9) && zoom.keyframes[2].zoom == 2.0);
        assert!(fuzzy(zoom.keyframes[3].t, 4.1) && zoom.keyframes[3].zoom == 1.0);
        let at_click = target_at(&segments, &[], 2.0, &ZoomStyle::default());
        assert!((at_click.scale - 2.0).abs() < 1e-9);
        let midway_in = target_at(&segments, &[], 1.7, &ZoomStyle::default());
        assert!(midway_in.scale > 1.1 && midway_in.scale < 1.9);
        let midway_out = target_at(&segments, &[], 3.5, &ZoomStyle::default());
        assert!(midway_out.scale > 1.1 && midway_out.scale < 1.9);
        assert!((target_at(&segments, &[], 4.2, &ZoomStyle::default()).scale - 1.0).abs() < 1e-9);
    }

    #[test]
    fn generated_click_zooms_separate_blocks_by_time_and_place() {
        let clicks = [
            ZoomClick { time: 0.667, x: 494.67, y: 513.33 },
            ZoomClick { time: 1.551, x: 824.0, y: 480.0 },
            ZoomClick { time: 4.624, x: 1618.67, y: 5.33 },
            ZoomClick { time: 7.705, x: 1678.67, y: 144.0 },
            ZoomClick { time: 8.402, x: 1521.33, y: 152.0 },
            ZoomClick { time: 9.217, x: 1730.67, y: 160.0 },
            ZoomClick { time: 10.007, x: 1506.67, y: 152.0 },
            ZoomClick { time: 10.952, x: 1418.67, y: 76.0 },
        ];
        let segments = generate_click_zooms(&clicks, 1920.0, 1080.0);
        assert_eq!(segments.len(), 3);
        let near = |actual: f64, expected: f64| assert!((actual - expected).abs() < 0.01, "{actual} != {expected}");
        near(segments[0].start, 0.067);
        near(segments[0].end, 3.438);
        near(segments[1].start, 4.024);
        near(segments[1].end, 6.514);
        near(segments[2].start, 7.105);
        near(segments[2].end, 13.052);
        // Close clicks in one cluster hold until 0.9 s after the last press.
        let hold = segments[0]
            .keyframes
            .iter()
            .rev()
            .find(|frame| frame.zoom > 1.5)
            .expect("zoomed keyframe");
        near(hold.t, 2.451);
    }

    #[test]
    fn separate_clusters_in_one_group_pan_between_click_targets() {
        let clicks = [
            ZoomClick { time: 1.0, x: 200.0, y: 300.0 },
            ZoomClick { time: 1.5, x: 1200.0, y: 300.0 },
        ];
        let segments = generate_click_zooms(&clicks, 1600.0, 900.0);
        assert_eq!(segments.len(), 1);
        let zoom = &segments[0];
        assert!(fuzzy(zoom.start, 0.4));
        assert!(fuzzy(zoom.end, 3.6));
        assert!(zoom.keyframes.iter().any(|frame| frame.x < 0.3 && frame.zoom > 1.5));
        assert!(zoom.keyframes.iter().any(|frame| frame.x > 0.6 && frame.zoom > 1.5));
    }

    // tests/test_zoomtimeline.cpp
    #[test]
    fn amendment_generation_rules() {
        let single = generate(&[5.0], 20.0);
        assert_eq!(single.len(), 1);
        assert!(fuzzy(single[0].start, 4.7) && fuzzy(single[0].end, 7.5));
        let merged = generate(&[5.0, 7.0], 20.0);
        assert_eq!(merged.len(), 1);
        assert!(fuzzy(merged[0].start, 4.7) && fuzzy(merged[0].end, 9.5));
        assert!(generate(&[19.5], 20.0).is_empty());
        assert!(fuzzy(generate(&[18.9], 20.0)[0].end, 19.2));
    }

    #[test]
    fn auto_follows_the_pointer_and_clamps_at_the_edge() {
        let style = ZoomStyle { snap_to_edges_ratio: 0.0, ..ZoomStyle::default() };
        let zooms = [zoom(0.0, 4.0)];
        let samples = [sample(0.0, 0.20, 0.30), sample(1.0, 0.30, 0.40), sample(2.0, 0.70, 0.65), sample(3.0, 0.75, 0.70)];
        let first = target_at(&zooms, &samples, 0.5, &style);
        assert!((first.center.x - 0.25).abs() < 0.0001);
        assert!((first.center.y - 0.35).abs() < 0.0001);
        let moved = target_at(&zooms, &samples, 1.5, &style);
        assert!((moved.center.x - 0.50).abs() < 0.0001);
        assert!((moved.center.y - 0.525).abs() < 0.0001);
        let edge = target_at(&zooms, &samples, 3.5, &style);
        assert!((edge.center.x - 0.75).abs() < 0.0001);
        assert!((edge.center.y - 0.70).abs() < 0.0001);
    }

    #[test]
    fn auto_target_holds_through_a_pointer_gap_and_jumps_on_reentry() {
        let style = ZoomStyle { snap_to_edges_ratio: 0.0, ..ZoomStyle::default() };
        let zooms = [zoom(0.0, 5.0)];
        let samples = [
            sample(0.0, 0.20, 0.30),
            sample(2.0, 0.20, 0.30),
            sample(2.0, 0.80, 0.70),
            sample(3.0, 0.80, 0.70),
        ];
        let held = target_at(&zooms, &samples, 1.0, &style);
        assert!((held.center.x - 0.20).abs() < 0.0001);
        assert!((held.center.y - 0.30).abs() < 0.0001);
        let after = target_at(&zooms, &samples, 2.5, &style);
        assert!((after.center.x - 0.80).abs() < 0.0001);
        assert!((after.center.y - 0.70).abs() < 0.0001);

        let late = [zoom(1.5, 5.0)];
        let before_return = target_at(&late, &samples, 1.8, &style);
        assert!((before_return.center.x - 0.20).abs() < 0.0001);
        assert!((before_return.center.y - 0.30).abs() < 0.0001);
    }

    #[test]
    fn a_fixed_target_stays_where_the_user_picked_it() {
        let mut fixed = zoom(0.0, 2.0);
        fixed.automatic_target = false;
        fixed.target = PointF::new(0.02, 0.98);
        let frame = target_at(&[fixed], &[sample(0.0, 0.02, 0.98)], 1.0, &ZoomStyle::default());
        assert!(fuzzy(frame.center.x, 0.02) && fuzzy(frame.center.y, 0.98));
    }

    #[test]
    fn baked_segments_mark_the_source_without_zooming_it_again() {
        let mut baked = zoom(0.0, 4.0);
        baked.baked = true;
        let frame = target_at(&[baked], &[sample(0.0, 0.2, 0.3)], 1.0, &ZoomStyle::default());
        assert_eq!(frame.scale, 1.0);
        assert_eq!(frame.center, PointF::new(0.5, 0.5));
    }

    #[test]
    fn manual_keyframes_follow_the_live_trajectory() {
        let mut manual = zoom(0.0, 4.0);
        manual.manual = true;
        manual.automatic_target = false;
        manual.level = 2.0;
        manual.target = PointF::new(0.5, 0.5);
        manual.keyframes = vec![
            crate::project::ZoomKeyframe { t: 1.0, zoom: 1.2, x: 0.2, y: 0.3 },
            crate::project::ZoomKeyframe { t: 2.0, zoom: 2.0, x: 0.6, y: 0.7 },
        ];
        let at = target_at(&[manual], &[], 1.5, &ZoomStyle::default());
        assert!((at.scale - 1.6).abs() < 0.001);
        assert!((at.center.x - 0.4).abs() < 0.001);
        assert!((at.center.y - 0.5).abs() < 0.001);
    }

    #[test]
    fn targets_serialize_as_auto_or_a_point() {
        let mut segment = zoom(0.0, 1.0);
        assert_eq!(target_to_json(&segment), Value::from("auto"));
        segment.automatic_target = false;
        segment.target = PointF::new(0.25, 1.0);
        assert_eq!(target_to_json(&segment).to_json(crate::compat::qjson::Format::Compact), r#"{"x":0.25,"y":1}"#);
    }
}
