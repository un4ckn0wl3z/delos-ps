fn main() {
    println!("cargo:rerun-if-env-changed=DELOSPS_VERSION");
    println!("cargo:rerun-if-changed=icon.ico");
    #[cfg(windows)]
    {
        let v = std::env::var("DELOSPS_VERSION").unwrap_or("0.0.0".into());
        let mut r = winresource::WindowsResource::new();
        r.set_icon("icon.ico").set("ProductName", "Delos PS").set("FileDescription", "Delos PS").set("ProductVersion", &v).set("FileVersion", &v);
        r.compile().expect("resources");
    }
}
