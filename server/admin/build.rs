fn main() {
    println!("cargo:rerun-if-changed=../common/driver/postgres/migrations");
}
