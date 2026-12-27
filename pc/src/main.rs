#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]
mod core;
mod headless;
#[cfg(feature = "ui")]
mod ui;

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    if args.first().is_some_and(|a| a == "--test") {
        if let Err(e) = headless::run(args[1..].to_vec()) { println!("error {e}"); std::process::exit(1); }
        return;
    }
    #[cfg(feature = "ui")]
    ui::run();
}
