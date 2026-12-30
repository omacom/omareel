//! The zoom and cursor motion of a recording, simulated with springs at 240 Hz (`MotionTrack`).

use crate::compat::cpp;
use crate::compat::geometry::PointF;
use crate::cursor_path::{self, CursorSample};
use crate::input_log::{InputEvent, InputKind};
use crate::project::{Project, Spring};
use crate::zoom_timeline;

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct MotionSample {
    pub zoom_scale: f64,
    pub zoom_cx: f64,
    pub zoom_cy: f64,
    pub zoom_center_velocity: f64,
    pub zoom_rigid: bool,
    pub cursor_x: f64,
    pub cursor_y: f64,
    pub cursor_scale: f64,
    pub cursor_opacity: f64,
    pub cursor_rotation: f64,
}

impl Default for MotionSample {
    fn default() -> MotionSample {
        MotionSample {
            zoom_scale: 1.0,
            zoom_cx: 0.5,
            zoom_cy: 0.5,
            zoom_center_velocity: 0.0,
            zoom_rigid: false,
            cursor_x: 0.5,
            cursor_y: 0.5,
            cursor_scale: 1.0,
            cursor_opacity: 1.0,
            cursor_rotation: 0.0,
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct RippleSample {
    pub x: f64,
    pub y: f64,
    pub progress: f64,
}

impl Default for RippleSample {
    fn default() -> RippleSample {
        RippleSample { x: 0.5, y: 0.5, progress: 0.0 }
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq)]
struct Click {
    down: f64,
    up: f64,
    position: PointF,
}

/// Built once per project change (the editor does it on a worker thread, so it is `Send`), then
/// sampled every frame.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct MotionTrack {
    duration: f64,
    samples: Vec<MotionSample>,
    clicks: Vec<Click>,
}

#[derive(Clone, Copy)]
struct SpringState {
    x: f64,
    velocity: f64,
}

impl SpringState {
    fn new(x: f64, velocity: f64) -> SpringState {
        SpringState { x, velocity }
    }
}

fn integrate(state: &mut SpringState, target: f64, spring: &Spring, dt: f64) {
    if spring.mass <= 0.0 || spring.stiffness <= 0.0 {
        state.x = target;
        state.velocity = 0.0;
        return;
    }
    let acceleration = (spring.stiffness * (target - state.x) - spring.damping * state.velocity) / spring.mass;
    state.velocity += acceleration * dt;
    state.x += state.velocity * dt;
}

impl MotionTrack {
    pub const SAMPLE_RATE: f64 = 240.0;
    /// The synthetic cursor stays for this long after a manual zoom ends.
    pub const MANUAL_ZOOM_CURSOR_TAIL: f64 = 0.7;

    /// Simulates `duration` seconds of a `source_width` x `source_height` recording from its
    /// input events and the project's zoom and cursor settings.
    pub fn build(
        duration: f64,
        source_width: i32,
        source_height: i32,
        events: &[InputEvent],
        project: &Project,
        capture_fps: f64,
    ) -> MotionTrack {
        let mut track = MotionTrack { duration: cpp::max(0.0, duration), ..MotionTrack::default() };
        let mut raw: Vec<CursorSample> = Vec::new();
        let mut visibility: Vec<(f64, bool)> = Vec::new();
        let mut has_pointer_input = false;
        let mut pointer_visible = true;
        let mut moved_while_hidden = false;
        let mut restart_next = false;
        for event in events {
            let normalized = PointF::new(
                event.position.x / f64::from(cpp::max(1, source_width)),
                event.position.y / f64::from(cpp::max(1, source_height)),
            );
            match event.kind {
                InputKind::Move => {
                    has_pointer_input = true;
                    if !pointer_visible {
                        moved_while_hidden = true;
                    }
                    if std::mem::take(&mut restart_next) {
                        if let Some(last) = raw.last() {
                            // Hold the last visible position until re-entry, then
                            // start the new path at this timestamp.
                            raw.push(CursorSample { time: event.time, position: last.position });
                        }
                    }
                    raw.push(CursorSample { time: event.time, position: normalized });
                }
                InputKind::ButtonDown => {
                    has_pointer_input = true;
                    track.clicks.push(Click {
                        down: event.time,
                        up: cpp::min(duration, event.time + 0.13),
                        position: normalized,
                    });
                }
                InputKind::ButtonUp => {
                    has_pointer_input = true;
                    if let Some(click) = track.clicks.iter_mut().rev().find(|click| click.up <= click.down + 0.130001) {
                        click.up = cpp::max(click.down, event.time);
                    }
                }
                InputKind::Scroll => has_pointer_input = true,
                InputKind::Visibility => {
                    if !event.visible {
                        if pointer_visible {
                            moved_while_hidden = false;
                        }
                        pointer_visible = false;
                        restart_next = false;
                    } else {
                        if !pointer_visible && !moved_while_hidden {
                            restart_next = true;
                        }
                        pointer_visible = true;
                    }
                    visibility.push((event.time, event.visible));
                }
                _ => {}
            }
        }
        let source_visible_at = |time: f64| -> bool {
            let mut visible = true;
            for &(at, state) in &visibility {
                if at > time {
                    break;
                }
                visible = state;
            }
            visible
        };
        // Samples are normalized, so the one-pixel threshold must be normalized too — otherwise
        // every move is "less than a pixel" and only the first and last samples survive.
        let raw = {
            let min_distance = 1.0 / f64::from(cpp::max(1, cpp::max(source_width, source_height)));
            let mut decimated = cursor_path::decimate_with_holds(&raw, capture_fps, min_distance);
            if decimated.is_empty() {
                decimated.push(CursorSample { time: 0.0, position: PointF::new(0.5, 0.5) });
            }
            decimated
        };

        // int(ceil(...)) + 1 in the C++: out of int range (a duration over about 103 days) x86-64
        // gives INT_MIN + 1 and aarch64 INT_MAX + 1, which wraps; either way the count is 1, as
        // the saturating cast and wrapping add give here.
        let count = cpp::max(1, ((track.duration * MotionTrack::SAMPLE_RATE).ceil() as i32).wrapping_add(1));
        track.samples.reserve(usize::try_from(count).unwrap_or(1));
        let initial_cursor = cursor_path::position_at(&raw, 0.0);
        let mut zoom_scale = SpringState::new(1.0, 0.0);
        let mut zoom_x = SpringState::new(0.5, 0.0);
        let mut zoom_y = SpringState::new(0.5, 0.0);
        let mut zoom_rigid = false;
        let mut cursor_x = SpringState::new(initial_cursor.x, 0.0);
        let mut cursor_y = SpringState::new(initial_cursor.y, 0.0);
        let mut cursor_scale = SpringState::new(1.0, 0.0);
        let shown_at_start = project.cursor.visible && has_pointer_input && source_visible_at(0.0);
        let mut cursor_opacity = SpringState::new(if shown_at_start { 1.0 } else { 0.0 }, 0.0);
        let mut cursor_rotation = SpringState::new(0.0, 0.0);
        let click_spring = Spring { mass: 0.3, stiffness: 300.0, damping: 30.0 };
        let dt = 1.0 / MotionTrack::SAMPLE_RATE;
        // Older baked manual zooms already have the zoom in the source. Their
        // intervals are where the synthetic cursor belongs: on screen during
        // the zoom and for a short tail after it, hidden between them. Editable
        // manual zooms (baked == false) are applied by the editor and do not
        // gate the cursor.
        let manual: Vec<(f64, f64)> = project
            .zooms
            .iter()
            .filter(|zoom| zoom.baked)
            .map(|zoom| (zoom.start, zoom.end + MotionTrack::MANUAL_ZOOM_CURSOR_TAIL))
            .collect();

        for i in 0..count {
            let time = cpp::min(track.duration, f64::from(i) / MotionTrack::SAMPLE_RATE);
            let manual_zoom = zoom_timeline::manual_at(&project.zooms, time);
            let keyframed_zoom = zoom_timeline::keyframed_at(&project.zooms, time);
            // Auto zoom follows the pointer exactly for its centre, as the
            // live manual camera does. Only the zoom level eases in and out.
            let auto_zoom = project.zooms.iter().any(|zoom| {
                !zoom.baked && !zoom.manual && time >= zoom.start && time <= zoom.end
            });
            let zoom_target = zoom_timeline::target_at(&project.zooms, &raw, time, &project.zoom_style);
            let rigid_target = (manual_zoom.is_some() && project.manual_zoom_rigid) || auto_zoom;
            // The live camera's keyframes are the compositor pointer. During a
            // manual zoom that pointer can also move through a pinch or key pan,
            // which evdev never sees, so follow the keyframe centre instead of
            // the input log.
            let cursor_target = manual_zoom.map_or_else(
                || cursor_path::position_at(&raw, time),
                |frame| frame.center,
            );
            let pressed = track.clicks.iter().any(|click| time >= click.down - 0.13 && time <= click.up);
            let manual_focus = manual.iter().any(|(start, end)| time >= *start && time <= *end);

            // A replay or a take whose input devices could not be read has no
            // pointer input at all. Keep the synthetic cursor hidden instead
            // of drawing a stationary one at the centre.
            let mut hidden = !project.cursor.visible || !has_pointer_input;
            if !hidden && !manual.is_empty() {
                hidden = !manual_focus;
            }
            if !hidden && !manual_focus && project.cursor.hide_when_idle_ms >= 0 {
                let mut previous = raw[0].time;
                let mut next = track.duration + 1.0;
                for movement in &raw {
                    if movement.time <= time {
                        previous = movement.time;
                    } else {
                        next = movement.time;
                        break;
                    }
                }
                hidden = time - previous > f64::from(project.cursor.hide_when_idle_ms) / 1000.0 && time < next - 0.25;
            }
            // The compositor pointer is not visible in games or any client
            // that hides it. Do not draw the synthetic cursor then, even while
            // relative mouse telemetry keeps moving.
            let source_visible = source_visible_at(time);
            let reentered = i > 0 && source_visible && !source_visible_at(time - dt);
            if !hidden && !source_visible {
                hidden = true;
            }
            let scale_target = if pressed {
                project.cursor.click_shrink
            } else if hidden {
                0.8
            } else {
                1.0
            };
            let previous_cursor = if manual_zoom.is_some() {
                zoom_timeline::manual_at(&project.zooms, time - 0.4).map_or(cursor_target, |frame| frame.center)
            } else {
                cursor_path::position_at(&raw, time - 0.4)
            };
            let rotation_target = cpp::clamp(
                (cursor_target.x - previous_cursor.x)
                    * f64::from(source_width)
                    * 0.03
                    * project.cursor.rotate_on_x_movement_ratio,
                -20.0,
                20.0,
            );
            let near_boundary = project.zoom_style.instant_animation
                && project.zooms.iter().any(|z| (time - z.start).abs() <= 0.1 || (time - z.end).abs() <= 0.1);
            if let Some(frame) = keyframed_zoom {
                if project.zoom_style.instant_animation {
                    if let Some(cut) = zoom_timeline::keyframed_cut_at(&project.zooms, time) {
                        zoom_scale = SpringState::new(cut.scale, 0.0);
                        zoom_x = SpringState::new(cut.center.x, 0.0);
                        zoom_y = SpringState::new(cut.center.y, 0.0);
                    } else {
                        zoom_scale = SpringState::new(frame.scale, 0.0);
                        zoom_x = SpringState::new(frame.center.x, 0.0);
                        zoom_y = SpringState::new(frame.center.y, 0.0);
                    }
                } else if i > 0 {
                    // Both generated click zooms and recorded manual traces
                    // carry timed waypoints, but the project's Motion presets
                    // still shape how the camera reaches each one.
                    integrate(&mut zoom_scale, frame.scale, &project.zoom_style.spring, dt);
                    integrate(&mut zoom_x, frame.center.x, &project.zoom_style.spring, dt);
                    integrate(&mut zoom_y, frame.center.y, &project.zoom_style.spring, dt);
                } else {
                    zoom_scale = SpringState::new(frame.scale, 0.0);
                    zoom_x = SpringState::new(frame.center.x, 0.0);
                    zoom_y = SpringState::new(frame.center.y, 0.0);
                }
            } else if near_boundary {
                zoom_scale = SpringState::new(zoom_target.scale, 0.0);
                zoom_x = SpringState::new(zoom_target.center.x, 0.0);
                zoom_y = SpringState::new(zoom_target.center.y, 0.0);
            } else if i > 0 && auto_zoom {
                // The level still eases, but the centre is the pointer sample
                // itself: no spring lag between the camera and the click.
                integrate(&mut zoom_scale, zoom_target.scale, &project.zoom_style.spring, dt);
                zoom_x = SpringState::new(zoom_target.center.x, 0.0);
                zoom_y = SpringState::new(zoom_target.center.y, 0.0);
            } else if i > 0 {
                integrate(&mut zoom_scale, zoom_target.scale, &project.zoom_style.spring, dt);
                integrate(&mut zoom_x, zoom_target.center.x, &project.zoom_style.spring, dt);
                integrate(&mut zoom_y, zoom_target.center.y, &project.zoom_style.spring, dt);
            }
            // Keep the rigid stage offset while a zoom is still easing back to
            // 1x after its block ends; dropping it immediately would jump an
            // off-center view sideways before the spring settles.
            if rigid_target {
                zoom_rigid = true;
            } else if manual_zoom.is_some() || zoom_scale.x <= 1.001 {
                zoom_rigid = false;
            }
            if i > 0 {
                if manual_zoom.is_some() || auto_zoom || !project.cursor.smoothing || reentered {
                    // The live camera and pointer are raw during a manual
                    // zoom; an auto zoom follows the same rule so the cursor
                    // stays on the camera centre instead of trailing it. A
                    // pointer re-entering the capture starts at its new spot
                    // instead of sliding from its old one.
                    cursor_x = SpringState::new(cursor_target.x, 0.0);
                    cursor_y = SpringState::new(cursor_target.y, 0.0);
                } else {
                    integrate(&mut cursor_x, cursor_target.x, &project.cursor.spring, dt);
                    integrate(&mut cursor_y, cursor_target.y, &project.cursor.spring, dt);
                }
                integrate(&mut cursor_scale, scale_target, &click_spring, dt);
                integrate(&mut cursor_opacity, if hidden { 0.0 } else { 1.0 }, &click_spring, dt);
                integrate(&mut cursor_rotation, rotation_target, &project.cursor.spring, dt);
            }
            track.samples.push(MotionSample {
                zoom_scale: zoom_scale.x,
                zoom_cx: zoom_x.x,
                zoom_cy: zoom_y.x,
                zoom_center_velocity: zoom_x.velocity.hypot(zoom_y.velocity),
                zoom_rigid,
                cursor_x: cursor_x.x,
                cursor_y: cursor_y.x,
                cursor_scale: cursor_scale.x,
                cursor_opacity: cursor_opacity.x,
                cursor_rotation: cursor_rotation.x,
            });
        }
        // Ripples ride on the cursor the viewer actually sees (the smoothed one),
        // not on the raw click position the spring may still be catching up to.
        for i in 0..track.clicks.len() {
            let at = track.sample(track.clicks[i].down);
            track.clicks[i].position = PointF::new(at.cursor_x, at.cursor_y);
        }
        track
    }

    /// The motion at `time`, interpolated between the two nearest samples.
    pub fn sample(&self, time: f64) -> MotionSample {
        if self.samples.is_empty() {
            return MotionSample::default();
        }
        let index = cpp::clamp(time, 0.0, self.duration) * MotionTrack::SAMPLE_RATE;
        let last = (self.samples.len() - 1) as i32;
        // int(index) in the C++ is out of range only for a NaN time, or an index past INT_MAX
        // (an infinite duration, or one over about 103 days, which has one sample). x86-64 then
        // indexes the samples with INT_MIN (undefined behaviour); this saturates and maps NaN to
        // 0 as aarch64 does, which gives NaN for a NaN or infinite index and the one sample
        // otherwise.
        let a = cpp::min(index as i32, last);
        let b = cpp::min(a + 1, last);
        let t = index - f64::from(a);
        let mix = |x: f64, y: f64| x + (y - x) * t;
        let (sa, sb) = (&self.samples[a as usize], &self.samples[b as usize]);
        MotionSample {
            zoom_scale: mix(sa.zoom_scale, sb.zoom_scale),
            zoom_cx: mix(sa.zoom_cx, sb.zoom_cx),
            zoom_cy: mix(sa.zoom_cy, sb.zoom_cy),
            zoom_center_velocity: mix(sa.zoom_center_velocity, sb.zoom_center_velocity),
            zoom_rigid: sa.zoom_rigid || sb.zoom_rigid,
            cursor_x: mix(sa.cursor_x, sb.cursor_x),
            cursor_y: mix(sa.cursor_y, sb.cursor_y),
            cursor_scale: mix(sa.cursor_scale, sb.cursor_scale),
            cursor_opacity: mix(sa.cursor_opacity, sb.cursor_opacity),
            cursor_rotation: mix(sa.cursor_rotation, sb.cursor_rotation),
        }
    }

    /// The click ripples showing at `time`: 0.45 s from each press.
    pub fn ripples(&self, time: f64) -> Vec<RippleSample> {
        let mut result = Vec::new();
        for click in &self.clicks {
            let age = time - click.down;
            if (0.0..=0.45).contains(&age) {
                result.push(RippleSample { x: click.position.x, y: click.position.y, progress: age / 0.45 });
            }
        }
        result
    }

    pub fn duration(&self) -> f64 {
        self.duration
    }

    /// The number of samples (`qsizetype` in the C++).
    pub fn size(&self) -> usize {
        self.samples.len()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const _: () = {
        const fn assert_send<T: Send>() {}
        assert_send::<MotionTrack>();
    };

    fn moves_to(time: f64, x: f64, y: f64) -> InputEvent {
        InputEvent { kind: InputKind::Move, time, position: PointF::new(x, y), ..InputEvent::default() }
    }

    #[test]
    fn stationary_pointer_stays_put_between_sync_samples() {
        let mut project = Project::defaults("idle-hold", 4.0);
        project.zooms.clear();
        project.cursor.hide_when_idle_ms = -1;
        project.cursor.smoothing = true;
        let mut events = vec![moves_to(0.0, 20.0, 50.0)];
        // The recorder's 10 Hz sync samples repeat a still pointer.
        for step in 1..=35 {
            events.push(moves_to(f64::from(step) * 0.1, 20.0, 50.0));
        }
        events.push(moves_to(3.6, 80.0, 50.0));
        events.push(moves_to(3.7, 80.0, 50.0));
        let track = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        for time in [1.0, 2.0, 3.0] {
            let at = track.sample(time);
            assert!((at.cursor_x - 0.2).abs() < 0.001, "cursor moved to {} at {time}", at.cursor_x);
        }
        assert!(track.sample(3.95).cursor_x > 0.75);
    }

    // tests/test_cursorpath.cpp
    // Regression: samples are normalized before decimation, so the one-pixel threshold must be
    // normalized too. With the bug only the first and last samples survived and the cursor
    // drifted in a straight line from start to end for the whole recording.
    #[test]
    fn decimation_keeps_intermediate_samples_in_normalized_space() {
        let mut project = Project::defaults("decimate", 2.0);
        project.zooms.clear();
        let mut events = Vec::new();
        for i in 0..=200 {
            let leg = f64::from(if i <= 100 { i } else { 200 - i }); // out to (100,100) and back to (0,0)
            events.push(moves_to(f64::from(i) / 100.0, leg, leg));
        }
        let track = MotionTrack::build(2.0, 200, 200, &events, &project, 60.0);
        let mid = track.sample(1.05); // just after the turnaround, spring settled
        assert!(
            mid.cursor_x > 0.35 && mid.cursor_y > 0.35,
            "cursor at {},{} — path collapsed to its endpoints",
            mid.cursor_x,
            mid.cursor_y
        );
    }

    #[test]
    fn spring_converges_without_two_percent_overshoot() {
        let mut project = Project::defaults("spring", 2.0);
        project.zooms.clear();
        let events = [moves_to(0.0, 0.0, 50.0), moves_to(0.1, 100.0, 50.0)];
        let track = MotionTrack::build(2.0, 100, 100, &events, &project, 60.0);
        let mut maximum = 0.0;
        for i in 0..=480 {
            maximum = cpp::max(maximum, track.sample(f64::from(i) / 240.0).cursor_x);
        }
        assert!(maximum <= 1.02);
        assert!(track.sample(2.0).cursor_x > 0.999);
    }

    #[test]
    fn manual_zoom_shows_the_cursor_only_around_its_intervals() {
        let mut project = Project::defaults("manual", 4.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "m1".into(),
            start: 1.0,
            end: 2.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.5, 0.5),
            baked: true,
            manual: true,
            keyframes: Vec::new(),
        }];
        let events = [moves_to(0.0, 20.0, 20.0), moves_to(3.9, 80.0, 80.0)];
        let track = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        assert!(track.sample(0.5).cursor_opacity < 0.05);
        assert!(track.sample(1.5).cursor_opacity > 0.95);
        // The tail after zoom-out still shows it, then it fades away.
        assert!(track.sample(2.6).cursor_opacity > 0.5);
        assert!(track.sample(3.8).cursor_opacity < 0.05);
        // The baked zoom never applies again: the source already has it.
        assert_eq!(track.sample(1.5).zoom_scale, 1.0);
    }

    #[test]
    fn missing_pointer_input_hides_the_synthetic_cursor() {
        let mut project = Project::defaults("missing-pointer", 2.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        let track = MotionTrack::build(2.0, 100, 100, &[], &project, 60.0);
        for time in [0.0, 0.5, 1.0, 2.0] {
            assert!(track.sample(time).cursor_opacity < 0.001, "cursor visible at {time}");
        }
        // Visibility metadata and keyboard events alone are still no pointer input.
        let no_pointer = [
            visibility_at(0.0, true),
            InputEvent { kind: InputKind::KeyDown, time: 0.5, ..InputEvent::default() },
        ];
        let track = MotionTrack::build(2.0, 100, 100, &no_pointer, &project, 60.0);
        assert!(track.sample(1.0).cursor_opacity < 0.001);
    }

    #[test]
    fn editable_manual_zoom_keeps_the_cursor_and_applies_the_zoom() {
        let mut project = Project::defaults("manual-editable", 4.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "m1".into(),
            start: 1.0,
            end: 2.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.5, 0.5),
            baked: false,
            manual: true,
            keyframes: Vec::new(),
        }];
        let events = [moves_to(0.0, 20.0, 20.0), moves_to(3.9, 80.0, 80.0)];
        let track = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        // The source is 1x, so the editor applies the manual zoom.
        assert!(track.sample(1.5).zoom_scale > 1.5);
        // The cursor is editable for the whole take, not only around the interval.
        assert!(track.sample(0.5).cursor_opacity > 0.95);
        assert!(track.sample(1.5).cursor_opacity > 0.95);
        assert!(track.sample(3.8).cursor_opacity > 0.95);
    }

    #[test]
    fn generated_zooms_honor_motion_presets_and_cut_animation() {
        let clicks = [zoom_timeline::ZoomClick { time: 2.0, x: 50.0, y: 50.0 }];
        let zooms = zoom_timeline::generate_click_zooms(&clicks, 100.0, 100.0);
        let project = Project::defaults("generated-motion", 5.0);
        let mut default = project.clone();
        default.zooms = zooms.clone();
        let default_track = MotionTrack::build(5.0, 100, 100, &[], &default, 60.0);
        let mut snappy = default.clone();
        snappy.zoom_style.spring = Spring { mass: 1.4, stiffness: 300.0, damping: 34.0 };
        let snappy_track = MotionTrack::build(5.0, 100, 100, &[], &snappy, 60.0);
        assert!(
            (default_track.sample(1.8).zoom_scale - snappy_track.sample(1.8).zoom_scale).abs() > 0.001,
            "the Motion preset did not change a generated zoom"
        );
        let mut instant = default.clone();
        instant.zoom_style.instant_animation = true;
        let instant_track = MotionTrack::build(5.0, 100, 100, &[], &instant, 60.0);
        assert!((instant_track.sample(1.8).zoom_scale - 1.0).abs() < 0.001, "cut-in animated");
        assert!(instant_track.sample(2.1).zoom_scale > 1.999, "cut-in did not reach the level");
    }

    #[test]
    fn editable_manual_zoom_honors_motion_presets_and_cut_animation() {
        let mut project = Project::defaults("manual-keyframes", 4.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.manual_zoom_rigid = true;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "m1".into(),
            start: 1.0,
            end: 3.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.5, 0.5),
            baked: false,
            manual: true,
            keyframes: vec![
                crate::project::ZoomKeyframe { t: 1.0, zoom: 1.2, x: 0.2, y: 0.3 },
                crate::project::ZoomKeyframe { t: 2.0, zoom: 2.0, x: 0.6, y: 0.7 },
            ],
        }];
        let default = MotionTrack::build(4.0, 100, 100, &[], &project, 60.0);
        let at = default.sample(1.5);
        assert!(at.zoom_scale > 1.2 && at.zoom_scale < 1.6, "manual zoom leaned on the keyframe directly");
        assert!(at.zoom_center_velocity > 0.01, "manual zoom does not drive motion blur");
        assert!(at.zoom_rigid);

        let mut snappy = project.clone();
        snappy.zoom_style.spring = Spring { mass: 1.4, stiffness: 300.0, damping: 34.0 };
        let snappy = MotionTrack::build(4.0, 100, 100, &[], &snappy, 60.0);
        assert!(
            snappy.sample(1.5).zoom_scale - default.sample(1.5).zoom_scale > 0.01,
            "the Motion preset did not change a manual zoom"
        );

        let mut instant = project.clone();
        instant.zoom_style.instant_animation = true;
        let instant = MotionTrack::build(4.0, 100, 100, &[], &instant, 60.0);
        assert!((instant.sample(0.5).zoom_scale - 1.0).abs() < 0.001);
        let cut = instant.sample(1.5);
        assert!((cut.zoom_scale - 2.0).abs() < 0.001, "manual cut-in animated");
        assert!((cut.zoom_cx - 0.5).abs() < 0.001 && (cut.zoom_cy - 0.5).abs() < 0.001);
        assert!((instant.sample(3.05).zoom_scale - 1.0).abs() < 0.001, "manual cut-out animated");
    }

    #[test]
    fn rigid_offset_stays_continuous_while_a_zoom_settles_out() {
        let mut project = Project::defaults("zoom-end", 4.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "z1".into(),
            start: 1.0,
            end: 2.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.2, 0.5),
            baked: false,
            manual: false,
            keyframes: Vec::new(),
        }];
        let events = [moves_to(0.0, 20.0, 50.0), moves_to(3.9, 20.0, 50.0)];
        let track = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        let rigid_offset = |time: f64| -> f64 {
            let s = track.sample(time);
            if !s.zoom_rigid || s.zoom_scale <= 1.001 {
                return 0.0;
            }
            let live = s.zoom_scale.max(1.0);
            let box_x = (0.5 - s.zoom_cx * live).min(0.0);
            let clamped = if box_x + live < 1.0 { 1.0 - live } else { box_x };
            clamped + s.zoom_cx * live - s.zoom_cx
        };
        let before = track.sample(1.999);
        let after = track.sample(2.001);
        assert!(before.zoom_scale > 1.9 && before.zoom_rigid);
        assert!(after.zoom_scale > 1.9, "the zoom should still be easing out after the block");
        assert!(after.zoom_rigid, "rigid offset dropped while the zoom was still settling");
        assert!(
            (rigid_offset(2.001) - rigid_offset(1.999)).abs() < 0.01,
            "rigid offset jumped from {} to {} at the block end",
            rigid_offset(1.999),
            rigid_offset(2.001)
        );
        let settled = track.sample(3.5);
        assert!(settled.zoom_scale <= 1.001 && !settled.zoom_rigid);
    }

    #[test]
    fn editable_manual_zoom_keeps_the_cursor_on_the_live_pointer() {
        let mut project = Project::defaults("manual-cursor", 3.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.cursor.smoothing = true;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "m1".into(),
            start: 1.0,
            end: 2.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.9, 0.9),
            baked: false,
            manual: true,
            keyframes: vec![crate::project::ZoomKeyframe { t: 1.0, zoom: 2.0, x: 0.9, y: 0.9 }],
        }];
        // A fast move inside the zoom: the smoothed cursor would still be near
        // the old position, but the live pointer is already at 0.9.
        let events = [moves_to(0.0, 10.0, 10.0), moves_to(1.4, 90.0, 90.0)];
        let track = MotionTrack::build(3.0, 100, 100, &events, &project, 60.0);
        let at = track.sample(1.45);
        assert!(at.cursor_x > 0.85 && at.cursor_y > 0.85);
    }

    #[test]
    fn editable_manual_zoom_cursor_follows_a_programmatic_pan() {
        let mut project = Project::defaults("manual-pan", 3.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.cursor.smoothing = true;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "m1".into(),
            start: 1.0,
            end: 2.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.5, 0.5),
            baked: false,
            manual: true,
            keyframes: vec![
                crate::project::ZoomKeyframe { t: 1.0, zoom: 2.0, x: 0.2, y: 0.2 },
                crate::project::ZoomKeyframe { t: 2.0, zoom: 2.0, x: 0.8, y: 0.8 },
            ],
        }];
        // The input log stays at 0.1: a pinch or key pan moved the compositor
        // pointer, which only the zoom trace records.
        let events = [moves_to(0.0, 10.0, 10.0)];
        let track = MotionTrack::build(3.0, 100, 100, &events, &project, 60.0);
        let at = track.sample(1.5);
        assert!((at.cursor_x - 0.5).abs() < 0.001);
        assert!((at.cursor_y - 0.5).abs() < 0.001);
    }

    fn visibility_at(time: f64, visible: bool) -> InputEvent {
        InputEvent { kind: InputKind::Visibility, time, visible, ..InputEvent::default() }
    }

    #[test]
    fn hide_when_idle_only_hides_when_set() {
        let mut project = Project::defaults("idle-setting", 4.0);
        project.zooms.clear();
        project.cursor.visible = true;
        let mut events = vec![moves_to(0.0, 20.0, 50.0)];
        for step in 1..=35 {
            events.push(moves_to(f64::from(step) * 0.1, 20.0, 50.0));
        }
        events.push(InputEvent { kind: InputKind::KeyDown, time: 0.5, ..InputEvent::default() });

        project.cursor.hide_when_idle_ms = -1;
        let off = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        for time in [0.5, 1.5, 2.5, 3.0] {
            assert!(off.sample(time).cursor_opacity > 0.95, "disabled idle hiding faded the cursor at {time}");
        }

        project.cursor.hide_when_idle_ms = 1500;
        let on = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        assert!(
            on.sample(3.0).cursor_opacity < 0.05,
            "enabled idle hiding kept the cursor visible after the delay"
        );
    }

    #[test]
    fn hides_the_cursor_while_the_compositor_pointer_is_hidden() {
        let mut project = Project::defaults("hidden-pointer", 4.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        let events = [
            visibility_at(0.0, false),
            moves_to(0.2, 20.0, 20.0),
            moves_to(1.0, 80.0, 80.0),
            visibility_at(2.0, true),
            moves_to(3.0, 60.0, 60.0),
        ];
        let track = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        assert!(track.sample(0.0).cursor_opacity < 0.05);
        assert!(track.sample(1.5).cursor_opacity < 0.05);
        assert!(track.sample(3.5).cursor_opacity > 0.95);
    }

    #[test]
    fn visibility_gap_holds_the_auto_zoom_and_starts_a_new_cursor_path() {
        let mut project = Project::defaults("hidden-gap", 4.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.cursor.smoothing = true;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "auto".into(),
            start: 0.0,
            end: 4.0,
            level: 2.0,
            automatic_target: true,
            target: PointF::default(),
            baked: false,
            manual: false,
            keyframes: Vec::new(),
        }];
        let events = [
            moves_to(0.0, 20.0, 20.0),
            visibility_at(1.0, false),
            visibility_at(2.0, true),
            moves_to(2.0, 80.0, 80.0),
            moves_to(3.0, 80.0, 80.0),
        ];
        let track = MotionTrack::build(4.0, 100, 100, &events, &project, 60.0);
        let gap = track.sample(1.5);
        assert!((gap.zoom_cx - 0.2).abs() < 0.05, "auto zoom drifted in gap to {}", gap.zoom_cx);
        assert!((gap.cursor_x - 0.2).abs() < 0.001);
        assert!(gap.cursor_opacity < 0.05);
        let reentered = track.sample(2.5);
        assert!((reentered.cursor_x - 0.8).abs() < 0.001);
    }

    #[test]
    fn hidden_pointer_stays_hidden_through_a_manual_zoom() {
        let mut project = Project::defaults("hidden-pointer-baked", 3.0);
        project.cursor.visible = true;
        project.cursor.hide_when_idle_ms = -1;
        project.zooms = vec![crate::project::ZoomSegment {
            id: "m1".into(),
            start: 1.0,
            end: 2.0,
            level: 2.0,
            automatic_target: false,
            target: PointF::new(0.5, 0.5),
            baked: true,
            manual: true,
            keyframes: Vec::new(),
        }];
        let events = [visibility_at(0.0, false), moves_to(1.5, 50.0, 50.0)];
        let track = MotionTrack::build(3.0, 100, 100, &events, &project, 60.0);
        assert!(track.sample(1.5).cursor_opacity < 0.05);
        assert!(track.sample(2.5).cursor_opacity < 0.05);
    }

    // Not in the C++ tests.
    #[test]
    fn clicks_ripple_where_the_smoothed_cursor_is() {
        let project = Project::defaults("ripples", 1.0);
        let down = InputEvent { kind: InputKind::ButtonDown, time: 0.5, position: PointF::new(50.0, 50.0), ..InputEvent::default() };
        let up = InputEvent { kind: InputKind::ButtonUp, time: 0.7, ..down.clone() };
        let track = MotionTrack::build(1.0, 100, 100, &[moves_to(0.0, 10.0, 20.0), down, up], &project, 60.0);
        assert_eq!(track.size(), 241);
        assert_eq!(track.duration(), 1.0);
        assert!(track.ripples(0.49).is_empty());
        let ripples = track.ripples(0.5 + 0.225);
        assert_eq!(ripples.len(), 1);
        assert_eq!((ripples[0].x, ripples[0].y), (track.sample(0.5).cursor_x, track.sample(0.5).cursor_y));
        assert!((ripples[0].progress - 0.5).abs() < 1e-12);
        assert!(track.ripples(0.96).is_empty());
        assert_eq!(MotionTrack::default().sample(1.0), MotionSample::default());
        assert_eq!(MotionTrack::build(f64::INFINITY, 100, 100, &[], &project, 60.0).size(), 1);
    }
}
