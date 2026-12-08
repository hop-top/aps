package acp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/interp"
	"hop.top/aps/internal/skills"
)

const (
	keyTerminalID = "terminalId"
	keySessionID  = "sessionId"
)

// SkillListParams represents parameters for skill/list method.
type SkillListParams struct {
	ProfileID string `json:"profileId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// SkillGetParams represents parameters for skill/get method.
type SkillGetParams struct {
	SkillID   string `json:"skillId"`
	ProfileID string `json:"profileId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// SkillInvokeParams represents parameters for skill/invoke method.
type SkillInvokeParams struct {
	SkillID   string                 `json:"skillId"`
	Script    string                 `json:"script"`
	Args      map[string]interface{} `json:"args,omitempty"`
	SessionID string                 `json:"sessionId"`
}

// SkillSummary represents a brief skill summary for ACP.
type SkillSummary struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Scripts     []string          `json:"scripts,omitempty"`
	Location    string            `json:"location,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// SkillDetail represents detailed skill information for ACP.
type SkillDetail struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	Scripts       []string          `json:"scripts,omitempty"`
	References    []string          `json:"references,omitempty"`
	Location      string            `json:"location"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	BodyContent   string            `json:"bodyContent,omitempty"`
}

// handleSkillList handles the skill/list method.
func (s *Server) handleSkillList(req *JSONRPCRequest) *JSONRPCResponse {
	var params SkillListParams
	if err := parseParams(req.Params, &params); err != nil {
		return s.errorResponse(req.ID, ErrInvalidParams)
	}

	// Determine profile ID
	profileID := params.ProfileID
	if profileID == "" {
		if params.SessionID != "" {
			// Get profile from session
			session, err := s.sessionManager.GetSession(params.SessionID)
			if err != nil {
				return s.errorResponse(req.ID, ErrSessionEnded)
			}
			profileID = session.ProfileID
		} else {
			// Use server's default profile
			profileID = s.profileID
		}
	}

	// Create registry and discover skills
	registry := newSkillRegistry(profileID)
	if err := registry.Discover(); err != nil {
		return s.errorResponse(req.ID, ErrInternalError)
	}

	// Convert to response format (filesystem-based: include location)
	skillList := registry.List()
	summaries := make([]SkillSummary, 0, len(skillList))
	for _, skill := range skillList {
		scriptList, _ := skill.ListScripts()
		summary := SkillSummary{
			ID:          skill.Name,
			Name:        skill.Name,
			Description: skill.Description,
			Scripts:     scriptList,
			Location:    skill.BasePath,
			Metadata:    skill.Metadata,
		}
		summaries = append(summaries, summary)
	}

	result := map[string]interface{}{
		"skills": summaries,
		"count":  len(summaries),
	}

	return s.successResponse(req.ID, result)
}

// handleSkillGet handles the skill/get method.
func (s *Server) handleSkillGet(req *JSONRPCRequest) *JSONRPCResponse {
	var params SkillGetParams
	if err := parseParams(req.Params, &params); err != nil {
		return s.errorResponse(req.ID, ErrInvalidParams)
	}

	if params.SkillID == "" {
		return s.errorResponse(req.ID, ErrInvalidParams)
	}

	// Determine profile ID
	profileID := params.ProfileID
	if profileID == "" {
		if params.SessionID != "" {
			// Get profile from session
			session, err := s.sessionManager.GetSession(params.SessionID)
			if err != nil {
				return s.errorResponse(req.ID, ErrSessionEnded)
			}
			profileID = session.ProfileID
		} else {
			// Use server's default profile
			profileID = s.profileID
		}
	}

	// Create registry and discover skills
	registry := newSkillRegistry(profileID)
	if err := registry.Discover(); err != nil {
		return s.errorResponse(req.ID, ErrInternalError)
	}

	// Get the specific skill
	skill, found := registry.Get(params.SkillID)
	if !found {
		return s.errorResponse(req.ID, ErrResourceNotFound)
	}

	// Get lists from skill
	scriptList, _ := skill.ListScripts()
	refList, _ := skill.ListReferences()

	// Convert to response format (filesystem-based: include location)
	detail := SkillDetail{
		ID:            skill.Name,
		Name:          skill.Name,
		Description:   skill.Description,
		License:       skill.License,
		Compatibility: skill.Compatibility,
		Scripts:       scriptList,
		References:    refList,
		Location:      skill.BasePath,
		Metadata:      skill.Metadata,
		BodyContent:   skill.BodyContent,
	}

	return s.successResponse(req.ID, detail)
}

// handleSkillInvoke handles the skill/invoke method.
func (s *Server) handleSkillInvoke(req *JSONRPCRequest) *JSONRPCResponse {
	var params SkillInvokeParams
	if err := parseParams(req.Params, &params); err != nil {
		return s.errorResponse(req.ID, ErrInvalidParams)
	}

	if params.SkillID == "" || params.Script == "" || params.SessionID == "" {
		return s.errorResponse(req.ID, ErrInvalidParams)
	}

	// Get session
	session, err := s.sessionManager.GetSession(params.SessionID)
	if err != nil {
		return s.errorResponse(req.ID, ErrSessionEnded)
	}

	// Check permission for skill invocation
	if !session.HasPermission("skill/invoke", params.SkillID) {
		return s.errorResponse(req.ID, ErrPermissionDenied)
	}

	registry := newSkillRegistry(session.ProfileID)
	if err := registry.Discover(); err != nil {
		return s.errorResponse(req.ID, ErrInternalError)
	}

	skill, found := registry.Get(params.SkillID)
	if !found {
		return s.errorResponse(req.ID, NewErrorResponse(ErrCodeResourceNotFound, "skill not found", map[string]interface{}{
			"skillId": params.SkillID,
		}))
	}

	scripts, err := skill.ListScripts()
	if err != nil {
		return s.errorResponse(req.ID, ErrInternalError)
	}
	if !containsScript(scripts, params.Script) {
		return s.errorResponse(req.ID, NewErrorResponse(ErrCodeResourceNotFound, "skill script not found", map[string]interface{}{
			"skillId": params.SkillID,
			"script":  params.Script,
		}))
	}

	denyInvoke := func(level core.IsolationLevel, reason error) *JSONRPCResponse {
		if level == "" {
			level = core.IsolationProcess
		}
		recordSkillAudit(skills.AuditEvent{
			EventType:      skills.AuditEventDenied,
			SkillName:      skill.Name,
			ScriptName:     params.Script,
			ProfileID:      session.ProfileID,
			SessionID:      params.SessionID,
			Protocol:       "acp",
			IsolationLevel: string(level),
			Reason:         reason.Error(),
		})
		return s.errorResponse(req.ID, NewErrorResponse(ErrCodePermissionDenied, "skill execution denied", reason.Error()))
	}

	profile, err := skills.LoadOptionalProfile(session.ProfileID)
	if err != nil {
		return denyInvoke("", err)
	}

	scriptPath, err := skills.ValidateScriptFile(skill, params.Script)
	if err != nil {
		return denyInvoke("", err)
	}

	level, err := skills.EnforceIsolationGate(profile, skill)
	if err != nil {
		return denyInvoke("", err)
	}

	prog, lead, err := interp.Resolve(strings.ToLower(filepath.Ext(params.Script)), scriptPath)
	if err != nil {
		return denyInvoke(level, err)
	}

	if err := skills.CheckAllowedTools(skill, profile, prog, params.Script); err != nil {
		return denyInvoke(level, err)
	}

	argsJSON, err := json.Marshal(params.Args)
	if err != nil {
		return s.errorResponse(req.ID, NewErrorResponse(ErrCodeInvalidParams, "invalid skill arguments", nil))
	}

	recordSkillAudit(skills.AuditEvent{
		EventType:      skills.AuditEventAllowed,
		SkillName:      skill.Name,
		ScriptName:     params.Script,
		ProfileID:      session.ProfileID,
		SessionID:      params.SessionID,
		Protocol:       "acp",
		IsolationLevel: string(level),
	})

	envMap := map[string]string{
		"APS_PROFILE_ID":      session.ProfileID,
		"APS_SESSION_ID":      params.SessionID,
		"APS_SKILL_ID":        skill.Name,
		"APS_SKILL_SCRIPT":    params.Script,
		"APS_SKILL_ARGS_JSON": string(argsJSON),
	}

	term, err := s.terminalManager.CreateTerminalWithEnv(
		prog,
		lead,
		skill.BasePath,
		envMap,
		profileEnvConfig(session.ProfileID),
	)
	if err != nil {
		return s.errorResponse(req.ID, NewErrorResponse(ErrCodeInternalError, "failed to invoke skill script", err.Error()))
	}

	result := map[string]interface{}{
		"runId":       fmt.Sprintf("skill_%s", term.ID),
		keyTerminalID: term.ID,
		keyStatus:     term.State(),
		"skillId":     skill.Name,
		"script":      params.Script,
		keySessionID:  params.SessionID,
		"profileId":   session.ProfileID,
		"location":    skill.BasePath,
	}

	return s.successResponse(req.ID, result)
}

func recordSkillAudit(ev skills.AuditEvent) {
	logger, err := skills.NewAuditLogger("")
	if err != nil {
		return
	}
	_ = logger.Record(ev)
}

func newSkillRegistry(profileID string) *skills.Registry {
	cfg := skills.DefaultConfig()
	return skills.NewRegistry(profileID, cfg.SkillSources, cfg.AutoDetectIDEPaths)
}

func containsScript(scripts []string, script string) bool {
	if script == "" || strings.Contains(script, "/") || strings.Contains(script, "\\") {
		return false
	}
	for _, candidate := range scripts {
		if candidate == script {
			return true
		}
	}
	return false
}
