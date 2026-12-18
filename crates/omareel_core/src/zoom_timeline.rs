//! Automatic zooms and the zoom target over time (`ZoomTimeline`).

use crate::compat::cpp;
use crate::compat::geometry::{PointF, RectF};
use crate::compat::qjson::{Object, Value};
use crate::cursor_path::CursorSample;
use crate::project::{ZoomSegment, ZoomStyle};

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
                result.push(ZoomSegment { id, start, end, level: 2.0, automatic_target: true, target: PointF::new(0.5, 0.5) });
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

fn snap_edges(target: PointF, level: f64, ratio: f64) -> PointF {
    let visible = 1.0 / cpp::max(1.0, level);
    let r = cpp::min(cpp::max(0.0, ratio), visible);
    let denominator = cpp::max(0.0001, 1.0 - 2.0 * r + 0.0001);
    let snapped = PointF::new(
        cpp::clamp((target.x - r) / denominator, 0.0, 1.0),
        cpp::clamp((target.y - r) / denominator, 0.0, 1.0),
    );
    clamp_center(snapped, level)
}

/// The zoom at `time`: the latest-starting segment covering it, aimed at a fixed target or
/// at the group of cursor positions the view can hold.
pub fn target_at(segments: &[ZoomSegment], samples: &[CursorSample], time: f64, style: &ZoomStyle) -> ZoomFrame {
    target_and_interest_at(segments, samples, time, style).0
}

/// What an active zoom is about before [`target_at`] keeps a full-screen zoom inside the frame:
/// the point itself, which a narrower view (auto-reframe's window, [`crate::reframe`]) can centre
/// on even near an edge. Normalised to the recording, like the cursor and zoom targets.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct ZoomInterest {
    /// A fixed target as set, or the middle of the cursor positions an automatic zoom holds.
    pub center: PointF,
    /// Whether the zoom aims at the cursor (an automatic target), whose group of positions may be
    /// wider than a narrow view, so the view should keep the cursor in it.
    pub automatic: bool,
}

enum Aim {
    Fixed(PointF),
    Group(PointF),
    Middle,
}

/// [`target_at`], and the zoom's [`ZoomInterest`] while one is active.
pub fn target_and_interest_at(
    segments: &[ZoomSegment],
    samples: &[CursorSample],
    time: f64,
    style: &ZoomStyle,
) -> (ZoomFrame, Option<ZoomInterest>) {
    target_and_interest_in(segments, samples, time, style, &RectF::new(0.0, 0.0, 1.0, 1.0))
}

/// [`target_and_interest_at`] in a recording cropped to `crop`: the zoom is kept inside the
/// crop, which is what the frame shows, and snapped to its edges, not the recording's. The
/// centre is still normalised to the recording.
pub fn target_and_interest_in(
    segments: &[ZoomSegment],
    samples: &[CursorSample],
    time: f64,
    style: &ZoomStyle,
    crop: &RectF,
) -> (ZoomFrame, Option<ZoomInterest>) {
    let width = crop.width.max(0.0001);
    let height = crop.height.max(0.0001);
    let Some((active, aim)) = aim_at(segments, samples, time, width, height) else { return (ZoomFrame::default(), None) };
    let into = |p: PointF| PointF::new((p.x - crop.x) / width, (p.y - crop.y) / height);
    let out = |p: PointF| PointF::new(crop.x + p.x * width, crop.y + p.y * height);
    match aim {
        Aim::Fixed(target) => (
            ZoomFrame { scale: active.level, center: out(clamp_center(into(target), active.level)) },
            Some(ZoomInterest { center: target, automatic: false }),
        ),
        Aim::Group(center) => (
            ZoomFrame {
                scale: active.level,
                center: out(snap_edges(into(center), active.level, style.snap_to_edges_ratio)),
            },
            Some(ZoomInterest { center, automatic: true }),
        ),
        Aim::Middle => {
            let center = out(PointF::new(0.5, 0.5));
            (ZoomFrame { scale: active.level, center }, Some(ZoomInterest { center, automatic: true }))
        }
    }
}

fn aim_at<'a>(
    segments: &'a [ZoomSegment],
    samples: &[CursorSample],
    time: f64,
    width: f64,
    height: f64,
) -> Option<(&'a ZoomSegment, Aim)> {
    let mut active: Option<&ZoomSegment> = None;
    for segment in segments {
        if time >= segment.start && time <= segment.end && active.is_none_or(|a| segment.start > a.start) {
            active = Some(segment);
        }
    }
    let active = active?;
    if !active.automatic_target {
        return Some((active, Aim::Fixed(active.target)));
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
    let Some(first) = relevant.first() else {
        return Some((active, Aim::Middle));
    };

    let max_width = 0.5 * width / active.level;
    let max_height = 0.7 * height / active.level;
    struct Group {
        start: f64,
        minimum: PointF,
        maximum: PointF,
    }
    let mut groups = vec![Group { start: first.time, minimum: first.position, maximum: first.position }];
    for sample in &relevant[1..] {
        let group = groups.last_mut().expect("starts with one group");
        let p = sample.position;
        let next_min = PointF::new(cpp::min(group.minimum.x, p.x), cpp::min(group.minimum.y, p.y));
        let next_max = PointF::new(cpp::max(group.maximum.x, p.x), cpp::max(group.maximum.y, p.y));
        if next_max.x - next_min.x <= max_width && next_max.y - next_min.y <= max_height {
            group.minimum = next_min;
            group.maximum = next_max;
        } else {
            groups.push(Group { start: sample.time, minimum: p, maximum: p });
        }
    }
    let mut active_group: Option<&Group> = None;
    for group in &groups {
        if group.start <= time {
            active_group = Some(group);
        } else {
            break;
        }
    }
    let Some(group) = active_group else {
        return Some((active, Aim::Middle));
    };
    Some((active, Aim::Group((group.minimum + group.maximum) / 2.0)))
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
        ZoomSegment { id: "z".into(), start, end, level: 2.0, automatic_target: true, target: PointF::default() }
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
    fn auto_groups_hold_and_retarget() {
        let style = ZoomStyle { snap_to_edges_ratio: 0.0, ..ZoomStyle::default() };
        let zooms = [zoom(0.0, 4.0)];
        let samples = [sample(0.0, 0.20, 0.30), sample(1.0, 0.30, 0.40), sample(2.0, 0.70, 0.65), sample(3.0, 0.75, 0.70)];
        let first = target_at(&zooms, &samples, 0.5, &style);
        let held = target_at(&zooms, &samples, 1.5, &style);
        assert_eq!(first.center, held.center);
        assert!((first.center.x - 0.25).abs() < 0.0001);
        assert!((first.center.y - 0.35).abs() < 0.0001);
        let second = target_at(&zooms, &samples, 2.1, &style);
        assert!(second.center.x > 0.6);
        assert_ne!(second.center, first.center);
    }

    #[test]
    fn auto_groups_fit_a_narrow_crop() {
        let zooms = [zoom(0.0, 2.0)];
        let crop = RectF::new(0.5, 0.0, 0.25, 1.0);
        let samples = [sample(0.0, 0.51, 0.5), sample(1.0, 0.73, 0.5)];
        for sample in samples {
            let (frame, _) = target_and_interest_in(&zooms, &samples, sample.time, &ZoomStyle::default(), &crop);
            assert!((frame.center.x - sample.position.x).abs() <= crop.width / (2.0 * frame.scale));
        }
    }

    #[test]
    fn edge_snap_keeps_viewport_inside_frame() {
        let frame = target_at(&[zoom(0.0, 2.0)], &[sample(0.0, 0.02, 0.98)], 1.0, &ZoomStyle::default());
        assert!(fuzzy(frame.center.x, 0.25) && fuzzy(frame.center.y, 0.75));
        let half = 0.5 / frame.scale;
        assert!(frame.center.x - half >= 0.0);
        assert!(frame.center.y + half <= 1.0);
    }

    #[test]
    fn targets_serialize_as_auto_or_a_point() {
        let mut segment = zoom(0.0, 1.0);
        assert_eq!(target_to_json(&segment), Value::from("auto"));
        segment.automatic_target = false;
        segment.target = PointF::new(0.25, 1.0);
        assert_eq!(target_to_json(&segment).to_json(crate::compat::qjson::Format::Compact), r#"{"x":0.25,"y":1}"#);
    }

    /// In a cropped recording a fixed zoom can aim anywhere in the crop: it is kept inside the
    /// crop, not the whole recording.
    #[test]
    fn zooms_stay_inside_the_crop_and_reach_its_edges() {
        // The right half of the recording, zoomed 2x at its right edge.
        let crop = RectF::new(0.5, 0.0, 0.5, 1.0);
        let mut fixed = zoom(0.0, 2.0);
        fixed.automatic_target = false;
        fixed.target = PointF::new(0.98, 0.5);
        let (frame, _) = target_and_interest_in(&[fixed.clone()], &[sample(0.0, 0.5, 0.5)], 1.0, &ZoomStyle::default(), &crop);
        // A quarter of the crop's width each side of the centre: 1 - 0.25 of the crop.
        assert!((frame.center.x - (0.5 + 0.75 * 0.5)).abs() < 1e-9, "{frame:?}");
        // Uncropped, the same target is held a quarter of the recording from its edge.
        let full = target_at(&[fixed], &[sample(0.0, 0.5, 0.5)], 1.0, &ZoomStyle::default());
        assert!((full.center.x - 0.75).abs() < 1e-9, "{full:?}");
    }

}
