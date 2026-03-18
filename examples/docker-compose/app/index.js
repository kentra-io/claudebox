const { createClient } = require("redis");
const { Client } = require("pg");

async function main() {
  // Connect to PostgreSQL
  const pg = new Client({
    host: "postgres",
    database: "demo",
    user: "demo",
    password: "demo",
  });
  await pg.connect();
  const { rows } = await pg.query("SELECT 1 AS result");
  console.log("PostgreSQL:", rows[0].result === 1 ? "OK" : "FAIL");
  await pg.end();

  // Connect to Redis
  const redis = createClient({ url: "redis://redis:6379" });
  await redis.connect();
  await redis.set("test", "hello");
  const val = await redis.get("test");
  console.log("Redis:", val === "hello" ? "OK" : "FAIL");
  await redis.disconnect();
}

main().catch(console.error);
