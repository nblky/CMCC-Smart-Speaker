// SPDX-License-Identifier: GPL-2.0-only
//! Optional local MCP stdio transport. Never opens an additional listener.
use crate::VERSION;
use crate::audio::{Backend, Command};
use serde_json::{Value, json};
use std::io::{self, BufRead, Read, Write};

const PROTOCOL: &str = "2025-11-25";
const MAX_LINE: u64 = 8192;

#[derive(PartialEq)]
enum Phase {
    New,
    Initializing,
    Ready,
}

fn tools() -> Value {
    json!({"tools":[
        {"name":"speaker_get_audio", "description":"Read CMCC-S1 volume, media mute and microphone mute state.",
         "inputSchema":{"type":"object","properties":{},"additionalProperties":false},
         "annotations":{"readOnlyHint":true}},
        {"name":"speaker_set_volume", "description":"Set media volume on CMCC-S1. Zero mutes and retains the last nonzero volume.",
         "inputSchema":{"type":"object","properties":{"percent":{"type":"integer","minimum":0,"maximum":100}},"required":["percent"],"additionalProperties":false}}
    ]})
}

fn failure(id: &Value, code: i32, message: &str) -> Value {
    json!({"jsonrpc":"2.0","id":id,"error":{"code":code,"message":message}})
}

fn dispatch(phase: &mut Phase, req: Value, speaker: &impl Backend) -> Option<Value> {
    let method = req["method"].as_str();
    let id = &req["id"];
    if req["jsonrpc"] != "2.0"
        || method.is_none()
        || (req.get("id").is_some() && !id.is_string() && !id.is_i64() && !id.is_u64())
    {
        return Some(failure(&Value::Null, -32600, "Invalid Request"));
    }
    if req.get("id").is_none() {
        if *phase == Phase::Initializing && method == Some("notifications/initialized") {
            *phase = Phase::Ready;
        }
        return None;
    }
    let params = &req["params"];
    let invalid = || Some(failure(id, -32602, "Invalid params"));
    let result = match method? {
        "initialize" if *phase == Phase::New => {
            if !params["protocolVersion"].is_string()
                || !params["capabilities"].is_object()
                || !params["clientInfo"]["name"].is_string()
                || !params["clientInfo"]["version"].is_string()
            {
                return invalid();
            }
            *phase = Phase::Initializing;
            json!({"protocolVersion":PROTOCOL,"capabilities":{"tools":{}},"serverInfo":{"name":"cmcc-sserverd","version":VERSION}})
        }
        "ping" => json!({}),
        _ if *phase != Phase::Ready => return Some(failure(id, -32002, "Server not initialized")),
        "tools/list" => tools(),
        "tools/call" => {
            let cmd = match params["name"].as_str() {
                Some("speaker_get_audio")
                    if params
                        .get("arguments")
                        .is_none_or(|v| v.as_object().is_some_and(|args| args.is_empty())) =>
                {
                    Command::State
                }
                Some("speaker_set_volume") if params["arguments"].is_object() => {
                    match serde_json::from_value(params["arguments"].clone()) {
                        Ok(v) => Command::Volume(v),
                        Err(_) => return invalid(),
                    }
                }
                _ => return invalid(),
            };
            match speaker.request(cmd) {
                Ok(state) => json!({"content":[{"type":"text","text":json!(state).to_string()}]}),
                Err(e) if e.kind() == io::ErrorKind::InvalidInput => return invalid(),
                Err(_) => {
                    json!({"isError":true,"content":[{"type":"text","text":"Audio unavailable"}]})
                }
            }
        }
        _ => return Some(failure(id, -32601, "Method not found")),
    };
    Some(json!({"jsonrpc":"2.0","id":id,"result":result}))
}

pub fn serve(speaker: &impl Backend) -> io::Result<()> {
    let mut phase = Phase::New;
    let mut input = io::stdin().lock();
    let mut output = io::stdout().lock();
    let mut line = Vec::new();
    loop {
        line.clear();
        let n = input
            .by_ref()
            .take(MAX_LINE + 1)
            .read_until(b'\n', &mut line)?;
        if n == 0 {
            return Ok(());
        }
        if n as u64 > MAX_LINE {
            return Err(io::Error::other("MCP message too large"));
        }
        let response = match serde_json::from_slice(&line) {
            Ok(req) => dispatch(&mut phase, req, speaker),
            Err(_) => Some(failure(&Value::Null, -32700, "Parse error")),
        };
        if let Some(response) = response {
            writeln!(output, "{response}")?;
            output.flush()?;
        }
    }
}
