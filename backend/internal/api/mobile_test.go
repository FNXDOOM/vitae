package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestMobileCapabilityBoundaries(t *testing.T) {
	t.Parallel()
	const base = "profiles.read dashboard.read applications.read documents.read"
	const coreWrites = " applications.create applications.status applications.firstSend"
	const localReads = " activity.read positions.read agentDrafts.read agentDrafts.documents agentDrafts.web profile.skills.read profile.basics.read"
	const localWrites = " applications.edit activity.change profile.addMatchSkill positions.change positions.unsave profile.skills.change profile.skills.renameGroup profile.skills.order profile.basics.change"
	const remoteReads = " gmail.read inbox.read calendar.read pdf.export pdf.styles documents.regenerationStatus documents.aiStatus"
	const remoteWrites = " documents.generate documents.refine documents.change documents.regenerateUnit positions.search positions.score agentDrafts.decide agentDrafts.prepare gmail.drafts gmail.reply gmail.delivery inbox.manage calendar.create calendar.change"
	local := config.Config{
		ApplicationDetails: true, Activity: true, MatchSkills: true, ProfileSkills: true, ProfileBasics: true,
		AgentReview: true, AgentDocuments: true, AgentPrepare: true,
		Positions: true, PositionUnsave: true, PositionSearch: true, PositionScore: true,
		GoDocumentAI: true, GoDocumentWrites: true, GoRegenerationEnabled: true, PDFRead: true,
		GmailRead: true, InboxManage: true, GmailDrafts: true, GmailReply: true, GmailDelivery: true,
		CalendarRead: true, CalendarCreate: true, CalendarChange: true,
	}
	all := local
	all.NextInternalURL = "https://next.example.invalid"
	orphan := all
	orphan.Activity, orphan.AgentReview, orphan.Positions = false, false, false
	orphan.GmailRead, orphan.CalendarRead = false, false
	for _, tc := range []struct {
		name     string
		cfg      config.Config
		readOnly bool
		want     string
	}{
		{"default", config.Config{}, false, base + coreWrites},
		{"default reader", config.Config{}, true, base},
		{"management writer", config.Config{ProfileManagement: true}, false, base + coreWrites + " profiles.manage.read profiles.manage.change"},
		{"management reader", config.Config{ProfileManagement: true, ProfileDeletion: true}, true, base + " profiles.manage.read"},
		{"management deletion", config.Config{ProfileManagement: true, ProfileDeletion: true}, false, base + coreWrites + " profiles.manage.read profiles.manage.change profiles.manage.delete"},
		{"deletion alone", config.Config{ProfileDeletion: true}, false, base + coreWrites},
		{"workspace reader", config.Config{WorkspaceFacts: true, WorkspaceDeletion: true}, true, base + " workspace.facts.read"},
		{"workspace writer", config.Config{WorkspaceApplications: true, WorkspaceDeletion: true}, false, base + coreWrites + " workspace.applications.read workspace.applications.change workspace.applications.delete"},
		{"target writer", config.Config{ProfileTarget: true}, false, base + coreWrites + " profile.target.read profile.target.change"},
		{"target reader", config.Config{ProfileTarget: true}, true, base + " profile.target.read"},
		{"asked skills writer", config.Config{ProfileAskedSkills: true}, false, base + coreWrites + " profile.askedSkills.read profile.askedSkills.change"},
		{"asked skills reader", config.Config{ProfileAskedSkills: true}, true, base + " profile.askedSkills.read"},
		{"order without sections", config.Config{ProfileEntryOrder: true}, false, base + coreWrites},
		{"order writer", config.Config{ProfileEntryOrder: true, ProfileProjects: true, ProfileEducation: true, ProfileExperience: true}, false, base + coreWrites + " profile.projects.read profile.projects.change profile.education.read profile.education.change profile.experience.read profile.experience.change profile.entryOrder.read profile.entryOrder.change"},
		{"order reader", config.Config{ProfileEntryOrder: true, ProfileEducation: true}, true, base + " profile.education.read profile.entryOrder.read"},
		{"references writer", config.Config{ProfileReferences: true}, false, base + coreWrites + " profile.references.read profile.references.change"},
		{"references reader", config.Config{ProfileReferences: true}, true, base + " profile.references.read"},
		{"custom writer", config.Config{ProfileCustomSections: true}, false, base + coreWrites + " profile.customSections.read profile.customSections.change"},
		{"custom reader", config.Config{ProfileCustomSections: true}, true, base + " profile.customSections.read"},
		{"certifications only", config.Config{ProfileCertifications: true}, false, base + coreWrites + " profile.certifications.read profile.certifications.change"},
		{"publications only", config.Config{ProfilePublications: true}, false, base + coreWrites + " profile.publications.read profile.publications.change"},
		{"resume entry reader", config.Config{ProfileCertifications: true, ProfilePublications: true}, true, base + " profile.certifications.read profile.publications.read"},
		{"education only", config.Config{ProfileEducation: true}, false, base + coreWrites + " profile.education.read profile.education.change"},
		{"projects only", config.Config{ProfileProjects: true}, false, base + coreWrites + " profile.projects.read profile.projects.change"},
		{"projects with skills", config.Config{ProfileProjects: true, ProfileSkills: true}, false, base + coreWrites + " profile.projects.read profile.projects.change profile.projects.linkSkills profile.skills.read profile.skills.change profile.skills.renameGroup profile.skills.order"},
		{"entry reader", config.Config{ProfileEducation: true, ProfileProjects: true, ProfileSkills: true}, true, base + " profile.projects.read profile.education.read profile.skills.read"},
		{"activity children only", config.Config{NoteUndo: true, InterviewPrep: true}, false, base + coreWrites},
		{"activity reader", config.Config{Activity: true, NoteUndo: true, InterviewPrep: true}, true, base + " activity.read"},
		{"activity writer", config.Config{Activity: true, NoteUndo: true, InterviewPrep: true}, false, base + coreWrites + " activity.read activity.change activity.deleteNote activity.tickPrep"},
		{"experience reader", config.Config{ProfileExperience: true}, true, base + " profile.experience.read"},
		{"experience writer", config.Config{ProfileExperience: true}, false, base + coreWrites + " profile.experience.read profile.experience.change"},
		{"experience management alone", config.Config{ExperienceManage: true}, false, base + coreWrites},
		{"experience management reader", config.Config{ProfileExperience: true, ExperienceManage: true, ProfileSkills: true}, true, base + " profile.experience.read profile.skills.read"},
		{"experience management", config.Config{ProfileExperience: true, ExperienceManage: true}, false, base + coreWrites + " profile.experience.read profile.experience.change profile.experience.manage"},
		{"experience skill links", config.Config{ProfileExperience: true, ExperienceManage: true, ProfileSkills: true}, false, base + coreWrites + " profile.experience.read profile.experience.change profile.experience.manage profile.experience.linkSkills profile.skills.read profile.skills.change profile.skills.renameGroup profile.skills.order"},
		{"save only", config.Config{Positions: true}, false, base + coreWrites + " positions.read positions.change"},
		{"language reader", config.Config{ProfileLanguages: true}, true, base + " profile.languages.read"},
		{"language writer", config.Config{ProfileLanguages: true}, false, base + coreWrites + " profile.languages.read profile.languages.change"},
		{"photo reader", config.Config{ProfilePhoto: true}, true, base + " profile.photo.read"},
		{"photo writer", config.Config{ProfilePhoto: true}, false, base + coreWrites + " profile.photo.read profile.photo.change profile.photo.restore"},
		{"no internal URL", local, false, base + coreWrites + localReads + localWrites},
		{"standalone review alone", config.Config{Standalone: true, AgentReview: true, AgentDocuments: true}, false, base + coreWrites + " agentDrafts.read agentDrafts.documents"},
		{"standalone rewrite checks", config.Config{Standalone: true, RegenerationStatus: true}, true, base + " documents.regenerationStatus"},
		{"standalone styles only", config.Config{Standalone: true, PDFStyles: true}, true, base + " pdf.styles"},
		{"standalone document checks", config.Config{Standalone: true, DocumentAIStatus: true}, false, base + coreWrites + " documents.aiStatus"},
		{"reader with all flags", all, true, base + localReads + remoteReads},
		{"writer with all flags", all, false, base + coreWrites + localReads + localWrites + remoteReads + remoteWrites},
		{"missing parent flags", orphan, false, base + coreWrites + " applications.edit profile.skills.read profile.skills.change profile.skills.renameGroup profile.skills.order profile.basics.read profile.basics.change pdf.export pdf.styles documents.change documents.generate documents.refine documents.regenerateUnit documents.regenerationStatus documents.aiStatus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := (&Server{config: tc.cfg}).capabilities(domain.Identity{ReadOnly: tc.readOnly})
			for _, name := range strings.Fields(tc.want) {
				if !got[name] {
					t.Errorf("missing capability %s", name)
				}
				delete(got, name)
			}
			for name, enabled := range got {
				if enabled {
					t.Errorf("unexpected capability %s", name)
				}
			}
		})
	}
}
