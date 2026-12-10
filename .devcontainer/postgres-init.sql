CREATE ROLE kourou_api NOLOGIN;
CREATE ROLE kourou_admin NOLOGIN;
CREATE ROLE kourou_devices NOLOGIN;
CREATE ROLE kourou_api_login LOGIN PASSWORD 'kourou' IN ROLE kourou_api;
CREATE ROLE kourou_admin_login LOGIN PASSWORD 'kourou' IN ROLE kourou_admin;
CREATE ROLE kourou_devices_login LOGIN PASSWORD 'kourou' IN ROLE kourou_devices;
