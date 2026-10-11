package main

import (
	"fmt"
	"log"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/lesson"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/database"
)

func main() {
	// 1. Load environment variables
	if err := godotenv.Load(".env"); err != nil {
		_ = godotenv.Load("../../../.env")
	}

	// 2. Connect to Database
	db, err := database.NewPostgresDB()
	if err != nil {
		log.Fatalf("❌ Database connection failed: %v", err)
	}

	log.Println("🚀 Starting Mock Lessons and Educational Content Database Seeder...")

	// 3. Ensure AutoMigrate is run to guarantee all tables and columns exist
	if err := db.AutoMigrate(
		&lesson.Subject{},
		&lesson.Unit{},
		&lesson.Lesson{},
		&lesson.LessonNote{},
		&lesson.LessonResource{},
		&lesson.UserLessonProgress{},
		&lesson.RevisionModule{},
		&lesson.PastPaper{},
		&lesson.LessonQA{},
		&lesson.AppConfig{},
	); err != nil {
		log.Fatalf("❌ AutoMigrate failed: %v", err)
	}
	log.Println("✅ Database schema verified.")

	// 4. Seed App Configs
	seedAppConfigs(db)

	// 5. Seed / Ensure Subjects
	subjects := seedSubjects(db)

	// 6. Seed Units & Lessons & Notes & Resources
	seedCurriculum(db, subjects)

	// 7. Seed Revision Modules
	seedRevisionModules(db, subjects)

	// 8. Seed Past Papers
	seedPastPapers(db, subjects)

	// 9. Seed Student Progress & Q&A
	seedProgressAndQA(db)

	log.Println("🎉 Mock lessons and all relevant tables populated successfully!")
}

// -------------------------------------------------------------
// App Configurations
// -------------------------------------------------------------
func seedAppConfigs(db *gorm.DB) {
	configs := []lesson.AppConfig{
		{
			Key:         "landing.hero_title",
			Value:       "Free A/L Students Sri Lanka - Learn Smarter. Score Higher.",
			Category:    "landing",
			Description: "Main Landing Page Headline",
		},
		{
			Key:         "landing.badge",
			Value:       "Official Platform For Sri Lankan Students",
			Category:    "landing",
			Description: "Header pill badge text",
		},
		{
			Key:         "support.hotline",
			Value:       "+94 77 123 4567",
			Category:    "contact",
			Description: "Student support helpline number",
		},
		{
			Key:         "motivation.daily_quote",
			Value:       "Success is not final, failure is not fatal: it is the courage to continue that counts. — Winston Churchill",
			Category:    "progress",
			Description: "Daily motivational banner quote",
		},
		{
			Key:         "platform.version",
			Value:       "v2.4.0",
			Category:    "general",
			Description: "Platform build release version",
		},
		{
			Key:         "platform.announcement",
			Value:       "2026 G.C.E. A/L Model Paper Series & Complete Unit Hubs Now Live!",
			Category:    "announcement",
			Description: "Global student announcement banner",
		},
	}

	for _, c := range configs {
		c.UpdatedAt = time.Now()
		var existing lesson.AppConfig
		if err := db.Where("key = ?", c.Key).First(&existing).Error; err != nil {
			db.Create(&c)
		} else {
			db.Model(&existing).Updates(c)
		}
	}
	log.Println("✅ App Configs seeded.")
}

// -------------------------------------------------------------
// Subjects
// -------------------------------------------------------------
func seedSubjects(db *gorm.DB) map[string]lesson.Subject {
	subjectDefs := []lesson.Subject{
		// Physical Science - Sinhala
		{Code: "CM", Name: "Combined Mathematics", Stream: "Physical Science", Medium: "Sinhala", Icon: "maths", Color: "#3B82F6", OrderIndex: 1},
		{Code: "PHY", Name: "Physics", Stream: "Physical Science", Medium: "Sinhala", Icon: "physics", Color: "#F97316", OrderIndex: 2},
		{Code: "CHE", Name: "Chemistry", Stream: "Physical Science", Medium: "Sinhala", Icon: "chemistry", Color: "#7C3AED", OrderIndex: 3},

		// Bio Science - Sinhala
		{Code: "BIO", Name: "Biology", Stream: "Bio Science", Medium: "Sinhala", Icon: "biology", Color: "#059669", OrderIndex: 1},
		{Code: "PHY-B", Name: "Physics", Stream: "Bio Science", Medium: "Sinhala", Icon: "physics", Color: "#F97316", OrderIndex: 2},
		{Code: "CHE-B", Name: "Chemistry", Stream: "Bio Science", Medium: "Sinhala", Icon: "chemistry", Color: "#7C3AED", OrderIndex: 3},

		// Physical Science - English
		{Code: "CM-E", Name: "Combined Mathematics", Stream: "Physical Science", Medium: "English", Icon: "maths", Color: "#3B82F6", OrderIndex: 1},
		{Code: "PHY-E", Name: "Physics", Stream: "Physical Science", Medium: "English", Icon: "physics", Color: "#F97316", OrderIndex: 2},
		{Code: "CHE-E", Name: "Chemistry", Stream: "Physical Science", Medium: "English", Icon: "chemistry", Color: "#7C3AED", OrderIndex: 3},

		// Bio Science - English
		{Code: "BIO-E", Name: "Biology", Stream: "Bio Science", Medium: "English", Icon: "biology", Color: "#059669", OrderIndex: 1},
		{Code: "PHY-BE", Name: "Physics", Stream: "Bio Science", Medium: "English", Icon: "physics", Color: "#F97316", OrderIndex: 2},
		{Code: "CHE-BE", Name: "Chemistry", Stream: "Bio Science", Medium: "English", Icon: "chemistry", Color: "#7C3AED", OrderIndex: 3},

		// Non Stream (Combined Maths + ICT)
		{Code: "ICT", Name: "Information & Communication Technology", Stream: "Non Stream (Combined Maths + ICT)", Medium: "Sinhala", Icon: "ict", Color: "#06B6D4", OrderIndex: 4},
		{Code: "ICT-E", Name: "Information & Communication Technology", Stream: "Non Stream (Combined Maths + ICT)", Medium: "English", Icon: "ict", Color: "#06B6D4", OrderIndex: 4},
	}

	result := make(map[string]lesson.Subject)
	for _, def := range subjectDefs {
		var sub lesson.Subject
		// Check by code and medium
		err := db.Where("code = ? AND medium = ?", def.Code, def.Medium).First(&sub).Error
		if err != nil {
			// Also check by name, stream, medium
			err = db.Where("name = ? AND stream = ? AND medium = ?", def.Name, def.Stream, def.Medium).First(&sub).Error
		}

		if err != nil {
			sub = def
			if err := db.Create(&sub).Error; err != nil {
				log.Printf("⚠️ Failed to create subject %s: %v", def.Name, err)
				continue
			}
			log.Printf("  ➕ Created Subject: %s (%s, %s) ID: %d", sub.Name, sub.Stream, sub.Medium, sub.ID)
		} else {
			// Update icon/color/order if empty
			sub.Icon = def.Icon
			sub.Color = def.Color
			sub.OrderIndex = def.OrderIndex
			db.Save(&sub)
		}

		key := fmt.Sprintf("%s_%s_%s", sub.Name, sub.Stream, sub.Medium)
		result[key] = sub
		// Also store by code
		result[sub.Code] = sub
	}

	log.Printf("✅ Subjects processed: %d total.", len(result))
	return result
}

// -------------------------------------------------------------
// Curriculum (Units, Lessons, Notes, Resources)
// -------------------------------------------------------------
type unitSeed struct {
	Number      int
	Name        string
	Description string
	Color       string
	Lessons     []lessonSeed
}

type lessonSeed struct {
	Number      int
	Title       string
	Instructor  string
	VideoURL    string
	DurationMin int
	LessonType  string
	IsLocked    bool
	Notes       []lessonNoteSeed
	Resources   []lessonResourceSeed
}

type lessonNoteSeed struct {
	SectionType     string // text, phase, tip
	Title           string
	ContentMarkdown string
	ImageURL        string
}

type lessonResourceSeed struct {
	Title    string
	FileURL  string
	FileType string
	FileSize string
	Color    string
}

func seedCurriculum(db *gorm.DB, subjects map[string]lesson.Subject) {
	// 1. Biology Curriculum
	bioUnits := []unitSeed{
		{
			Number:      1,
			Name:        "Cell Biology",
			Description: "Fundamental unit of life, cell structure, membrane transport, and division",
			Color:       "#059669",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Introduction to Cells & Microscopy",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 22,
					LessonType:  "Video & Summary",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Cell Theory & Principles",
							ContentMarkdown: `The **Cell Theory** forms the universal baseline of modern biology. Formulated by Schleiden, Schwann, and Virchow:
1. All living organisms are composed of one or more cells.
2. The cell is the basic structural and functional unit of life.
3. All cells arise only from pre-existing cells via division (*Omnis cellula e cellula*).

### Comparison of Light vs. Electron Microscopy
* **Light Microscope (LM):** Max useful magnification $\approx 1000\times$, resolving limit $\approx 200\text{ nm}$ (limited by wavelength of visible light $\lambda \approx 400\text{--}700\text{ nm}$).
* **Transmission Electron Microscope (TEM):** Uses electron beam ($\lambda \approx 0.005\text{ nm}$), resolving power down to $0.2\text{ nm}$, ideal for internal ultrastructure.
* **Scanning Electron Microscope (SEM):** Scans specimen surfaces coated in thin gold/platinum layer for 3D topography.`,
						},
						{
							SectionType: "tip",
							Title:       "A/L Exam Tip: Resolving Power",
							ContentMarkdown: `Remember: **Resolving power** is the minimum distance between two points at which they can still be distinguished as separate entities. Resolution is inversely proportional to wavelength ($\text{Resolution} \propto \frac{\lambda}{2\text{NA}}$). Never confuse magnification with resolution!`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Cell Ultrastructure Diagram Pack",
							FileURL:  "https://cdn.learnsteer.lk/resources/biology-cell-diagrams.pdf",
							FileType: "PDF",
							FileSize: "3.4 MB",
							Color:    "from-emerald-500 to-teal-600",
						},
						{
							Title:    "Microscopy Formula & Practical Notes",
							FileURL:  "https://cdn.learnsteer.lk/resources/microscopy-guide.pdf",
							FileType: "PDF",
							FileSize: "1.2 MB",
							Color:    "from-blue-500 to-indigo-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Cell Membrane Structure & Fluid Mosaic Model",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 29,
					LessonType:  "Detailed Diagramming",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "The Fluid Mosaic Model (Singer & Nicolson, 1972)",
							ContentMarkdown: `The plasma membrane consists of an amphipathic phospholipid bilayer with embedded globular proteins:
* **Phospholipids:** Hydrophilic phosphate head (polar, faces aqueous intra/extracellular fluid) and two hydrophobic fatty acid tails (non-polar, face inward).
* **Cholesterol:** Acts as a bidirectional temperature buffer for fluidity:
  * At high temperatures ($37^\circ\text{C}$): Restricts phospholipid motion, reducing fluidity.
  * At low temperatures: Prevents close packing of fatty acid tails, hindering solidification.
* **Integral Membrane Proteins:** Span the bilayer (transmembrane), functioning as transport channels, carriers, and signal receptors.
* **Peripheral Proteins:** Loosely attached to membrane surface, often tethered to the cytoskeleton.`,
						},
						{
							SectionType: "tip",
							Title:       "Key Definition for Structured Essay",
							ContentMarkdown: `Why is it termed "Fluid Mosaic"?
* **Fluid:** Phospholipids and many proteins move laterally within the bilayer.
* **Mosaic:** Diverse proteins are studded randomly across the phospholipid sea like mosaic tiles.`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Membrane Transport Summary Chart",
							FileURL:  "https://cdn.learnsteer.lk/resources/membrane-transport.pdf",
							FileType: "PDF",
							FileSize: "2.1 MB",
							Color:    "from-purple-500 to-indigo-600",
						},
					},
				},
				{
					Number:      3,
					Title:       "Lesson 3: Cell Division: Mitosis & Cell Cycle",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 32,
					LessonType:  "Animation Pack",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Introduction to Mitosis & Equational Division",
							ContentMarkdown: `Mitosis is nuclear division giving rise to two genetically identical daughter nuclei with the identical diploid chromosome number ($2n \rightarrow 2n$).
It is essential for growth, tissue repair, vegetative propagation, and asexual reproduction.`,
						},
						{
							SectionType: "phase",
							Title:       "Phase 1: Interphase",
							ContentMarkdown: `Before entering mitosis, the cell completes Interphase (comprising ~90% of cell cycle time):
* **$G_1$ Phase (First Gap):** Rapid cell growth, intense metabolic activity, organelle duplication.
* **$S$ Phase (Synthesis):** Replication of nuclear DNA ($2C \rightarrow 4C$ DNA content; chromosome number remains $2n$). Centrosome duplicates.
* **$G_2$ Phase (Second Gap):** Synthesis of tubulin proteins for spindle fibres, final preparation for M-phase.`,
						},
						{
							SectionType: "phase",
							Title:       "Phase 2: Prophase & Metaphase",
							ContentMarkdown: `* **Prophase:** Chromatin condenses into visible distinct chromosomes. Nucleolus disappears. Mitotic spindle starts forming.
* **Prometaphase:** Nuclear envelope breaks down into vesicles. Kinetochores form at centromeres and attach to spindle microtubules.
* **Metaphase:** Chromosomes align symmetrically along the equatorial **metaphase plate**. Centrosomes reach opposite poles.`,
						},
						{
							SectionType: "phase",
							Title:       "Phase 3: Anaphase & Telophase",
							ContentMarkdown: `* **Anaphase:** Sister chromatids separate synchronously at centromeres, becoming individual daughter chromosomes. Kinetochore microtubules depolymerize, pulling chromosomes towards opposite poles.
* **Telophase:** Nuclear envelopes reform around both sets of daughter chromosomes. Chromosomes decondense back into diffuse chromatin. Nucleoli reappear. Spindle disassembles.`,
						},
						{
							SectionType: "tip",
							Title:       "Exam Tip: Chromosome vs Chromatid Count",
							ContentMarkdown: `In human somatic cells ($2n = 46$):
* At Metaphase: 46 chromosomes, 92 sister chromatids ($4C$ DNA).
* At Anaphase: 92 separated chromosomes, 0 chromatids ($4C$ DNA).
* After Cytokinesis: Each daughter cell has 46 chromosomes ($2C$ DNA).`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Mitosis Diagram Pack",
							FileURL:  "https://cdn.learnsteer.lk/mitosis.pdf",
							FileType: "PDF",
							FileSize: "4.2 MB",
							Color:    "from-red-500 to-rose-600",
						},
						{
							Title:    "Full Unit Notes: Mitosis & Meiosis",
							FileURL:  "https://cdn.learnsteer.lk/notes.docx",
							FileType: "DOCX",
							FileSize: "1.11 MB",
							Color:    "from-blue-500 to-indigo-600",
						},
						{
							Title:    "Practice MCQ Set with Explanations",
							FileURL:  "https://cdn.learnsteer.lk/mcq.pdf",
							FileType: "PDF",
							FileSize: "389 KB",
							Color:    "from-emerald-500 to-teal-600",
						},
					},
				},
				{
					Number:      4,
					Title:       "Lesson 4: Cytoplasmic Organelles & Functions",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 45,
					LessonType:  "Interactive Tour",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Endomembrane System",
							ContentMarkdown: `The endomembrane system includes:
* **Endoplasmic Reticulum (ER):**
  * *Rough ER:* Studded with 80S ribosomes; synthesizes secretory proteins and glycoproteins.
  * *Smooth ER:* Lacks ribosomes; lipid and steroid synthesis, carbohydrate metabolism, and detoxification of drugs ($Ca^{2+}$ storage in sarcoplasmic reticulum).
* **Golgi Apparatus:** Polarized structure (cis face accepts ER vesicles; trans face ships modified vesicles). Modifies, sorts, and packages macromolecules.
* **Lysosomes:** Acidic digestive organelles containing hydrolytic enzymes ($\text{pH} \approx 5.0$). Perform autophagy and phagocytosis.`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Organelle Function Cross-Reference Matrix",
							FileURL:  "https://cdn.learnsteer.lk/resources/organelles-matrix.pdf",
							FileType: "PDF",
							FileSize: "1.8 MB",
							Color:    "from-amber-500 to-orange-600",
						},
					},
				},
				{
					Number:      5,
					Title:       "Lesson 5: Cellular Transport: Osmosis, Diffusion & Active Transport",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 38,
					LessonType:  "Concept Map",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Water Potential Equation in Plant Cells",
							ContentMarkdown: `Water potential ($\Psi_w$) dictates water movement:
$$\Psi_w = \Psi_s + \Psi_p$$
Where:
* $\Psi_w$ = Total water potential of cell
* $\Psi_s$ = Solute potential (osmotic potential, always $\le 0$)
* $\Psi_p$ = Pressure potential (turgor pressure, usually $\ge 0$)

At full turgor: $\Psi_w = 0$ (maximum value).
At incipient plasmolysis: $\Psi_p = 0$, so $\Psi_w = \Psi_s$.`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Water Potential Problem Set & Answers",
							FileURL:  "https://cdn.learnsteer.lk/resources/water-potential-problems.pdf",
							FileType: "PDF",
							FileSize: "890 KB",
							Color:    "from-indigo-500 to-blue-600",
						},
					},
				},
			},
		},
		{
			Number:      2,
			Name:        "Chemical & Cellular Basis of Life",
			Description: "Biomolecules, enzymes, bioenergetics, and cellular respiration",
			Color:       "#0284c7",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Water & Carbohydrates in Living Systems",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 35,
					LessonType:  "Video & Summary",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Unique Physical and Chemical Properties of Water",
							ContentMarkdown: `Water ($H_2O$) is a polar solvent capable of hydrogen bonding:
1. **High specific heat capacity ($4.184\text{ J g}^{-1}\text{ K}^{-1}$):** Buffers aquatic habitats against temperature swings.
2. **High latent heat of vaporization:** Crucial for evaporative cooling (transpiration in plants, sweating in humans).
3. **Maximum density at $4^\circ\text{C}$:** Ice floats, insulating water bodies from bottom freeze.
4. **Cohesion & Adhesion:** Drives capillary action and ascent of xylem sap through transpirational pull.`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Biomolecules Chemical Structure Chart",
							FileURL:  "https://cdn.learnsteer.lk/resources/biomolecules.pdf",
							FileType: "PDF",
							FileSize: "3.1 MB",
							Color:    "from-cyan-500 to-blue-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Proteins & Enzyme Kinetics",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 42,
					LessonType:  "Worked Examples",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Enzyme Action & Induced Fit Model",
							ContentMarkdown: `Enzymes lower the activation energy ($E_a$) of biological reactions without changing the overall free energy change ($\Delta G$).
* **Michaelis-Menten Kinetics:** $V_{max}$ is reached when all active sites are saturated with substrate.
* **$K_m$ (Michaelis Constant):** Substrate concentration at which velocity is $\frac{1}{2}V_{max}$. Lower $K_m$ means higher affinity.
* **Competitive Inhibition:** Increases apparent $K_m$, $V_{max}$ unchanged.
* **Non-Competitive Inhibition:** Decreases $V_{max}$, $K_m$ unchanged.`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Enzyme Inhibition Graphs & Diagnostic Sheet",
							FileURL:  "https://cdn.learnsteer.lk/resources/enzymes-graphs.pdf",
							FileType: "PDF",
							FileSize: "1.4 MB",
							Color:    "from-rose-500 to-red-600",
						},
					},
				},
				{
					Number:      3,
					Title:       "Lesson 3: Cellular Respiration: Glycolysis to Oxidative Phosphorylation",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 48,
					LessonType:  "Interactive Tour",
					IsLocked:    true,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "ATP Yield Breakdown per Glucose Molecule",
							ContentMarkdown: `$$\text{C}_6\text{H}_{12}\text{O}_6 + 6\text{O}_2 \longrightarrow 6\text{CO}_2 + 6\text{H}_2\text{O} + 30\text{--}32\text{ ATP}$$
* **Glycolysis (Cytosol):** Net 2 ATP (substrate-level) + 2 NADH.
* **Link Reaction (Mitochondrial Matrix):** 2 Pyruvate $\rightarrow$ 2 Acetyl-CoA + 2 NADH + 2 $\text{CO}_2$.
* **Krebs Cycle (Matrix):** 2 ATP + 6 NADH + 2 $\text{FADH}_2$ + 4 $\text{CO}_2$.
* **Oxidative Phosphorylation (Inner Membrane):** Chemiosmosis driven by proton gradient across ATP synthase.`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Metabolic Pathway Wallchart",
							FileURL:  "https://cdn.learnsteer.lk/resources/respiration-wallchart.pdf",
							FileType: "PDF",
							FileSize: "4.5 MB",
							Color:    "from-emerald-500 to-green-600",
						},
					},
				},
			},
		},
		{
			Number:      3,
			Name:        "Evolution & Diversity of Organisms",
			Description: "Mechanisms of evolution and classification of living kingdoms",
			Color:       "#9333ea",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Natural Selection & Hardy-Weinberg Equilibrium",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 36,
					LessonType:  "Case Study Video",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Hardy-Weinberg Equation",
							ContentMarkdown: `For a population in genetic equilibrium:
$$p + q = 1$$
$$p^2 + 2pq + q^2 = 1$$
Where:
* $p$ = Frequency of dominant allele $A$
* $q$ = Frequency of recessive allele $a$
* $p^2$ = Frequency of homozygous dominant genotype $AA$
* $2pq$ = Frequency of heterozygous genotype $Aa$
* $q^2$ = Frequency of homozygous recessive genotype $aa$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Population Genetics Practice Calculations",
							FileURL:  "https://cdn.learnsteer.lk/resources/hardy-weinberg.pdf",
							FileType: "PDF",
							FileSize: "1.1 MB",
							Color:    "from-purple-500 to-violet-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Plant Kingdom (Plantae) & Alternation of Generations",
					Instructor:  "Dr. S. Perera",
					VideoURL:    "https://www.youtube.com/embed/fJfTDc3WzQ8",
					DurationMin: 44,
					LessonType:  "Video & Diagramming",
					IsLocked:    true,
				},
			},
		},
	}

	// 2. Physics Curriculum
	phyUnits := []unitSeed{
		{
			Number:      1,
			Name:        "Measurement & Units",
			Description: "SI units, dimensional analysis, and fractional error propagation",
			Color:       "#F97316",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Physical Quantities, SI Units & Dimensions",
					Instructor:  "Eng. K. Wickramasinghe",
					VideoURL:    "https://www.youtube.com/embed/URUJD5NEXC8",
					DurationMin: 28,
					LessonType:  "Video & Theory",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Dimensional Homogeneity",
							ContentMarkdown: `Every valid physical equation must be **dimensionally homogeneous**—every term separated by $+$ or $-$ or $=$ must share the identical dimensions.

### Fundamental Base Dimensions in Mechanics
* Mass: $[M]$
* Length: $[L]$
* Time: $[T]$

### Derived Physical Dimensions:
* Velocity: $[v] = [L T^{-1}]$
* Acceleration: $[a] = [L T^{-2}]$
* Force: $[F] = [M L T^{-2}]$
* Energy / Work: $[W] = [M L^2 T^{-2}]$
* Power: $[P] = [M L^2 T^{-3}]$
* Pressure: $[P] = [M L^{-1} T^{-2}]$`,
						},
						{
							SectionType: "tip",
							Title:       "Exam Tip: Constants with Dimensions",
							ContentMarkdown: `Beware! Universal Gravitational Constant ($G$), Planck's constant ($h$), and Permittivity of free space ($\varepsilon_0$) are NOT dimensionless:
$$[G] = [M^{-1} L^3 T^{-2}]$$
$$[h] = [M L^2 T^{-1}]$$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Complete Dimensional Analysis Formula Sheet",
							FileURL:  "https://cdn.learnsteer.lk/resources/physics-dimensions.pdf",
							FileType: "PDF",
							FileSize: "1.9 MB",
							Color:    "from-amber-500 to-orange-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Errors, Uncertainty & Vernier Caliper / Micrometer",
					Instructor:  "Eng. K. Wickramasinghe",
					VideoURL:    "https://www.youtube.com/embed/URUJD5NEXC8",
					DurationMin: 34,
					LessonType:  "Practical Demonstration",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Fractional Error Propagation Rules",
							ContentMarkdown: `For measured quantities $x, y$ with uncertainties $\Delta x, \Delta y$:
1. **Sum & Difference:** $z = x \pm y \implies \Delta z = \Delta x + \Delta y$
2. **Product & Quotient:** $z = \frac{x^n \cdot y^m}{w^k}$
$$\frac{\Delta z}{z} = n\frac{\Delta x}{x} + m\frac{\Delta y}{y} + k\frac{\Delta w}{w}$$
3. **Percentage Error:** $\% \text{ Error} = \frac{\Delta z}{z} \times 100\%$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Measuring Instruments Calibration & Lab Guide",
							FileURL:  "https://cdn.learnsteer.lk/resources/instruments-lab-guide.pdf",
							FileType: "PDF",
							FileSize: "2.6 MB",
							Color:    "from-orange-500 to-red-600",
						},
					},
				},
			},
		},
		{
			Number:      2,
			Name:        "Mechanics",
			Description: "Kinematics, Newton's laws, energy, momentum, and circular motion",
			Color:       "#ea580c",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Linear Kinematics & Motion Graphs",
					Instructor:  "Eng. K. Wickramasinghe",
					VideoURL:    "https://www.youtube.com/embed/URUJD5NEXC8",
					DurationMin: 40,
					LessonType:  "Video & Summary",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Equations of Uniformly Accelerated Motion",
							ContentMarkdown: `For constant acceleration $a$:
1. $v = u + at$
2. $s = ut + \frac{1}{2}at^2$
3. $v^2 = u^2 + 2as$
4. $s = \left(\frac{u + v}{2}\right)t$

### Motion Graph Rules:
* Velocity-Time Graph:
  * $\text{Gradient} = \frac{dv}{dt} = \text{Acceleration } a$
  * $\text{Area under curve} = \int v \, dt = \text{Displacement } s$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Kinematics Graph Analysis & Model Solutions",
							FileURL:  "https://cdn.learnsteer.lk/resources/kinematics-graphs.pdf",
							FileType: "PDF",
							FileSize: "3.2 MB",
							Color:    "from-red-500 to-rose-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Newton's Laws & Friction on Inclined Planes",
					Instructor:  "Eng. K. Wickramasinghe",
					VideoURL:    "https://www.youtube.com/embed/URUJD5NEXC8",
					DurationMin: 46,
					LessonType:  "Problem Solving",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Free Body Diagrams & Friction Laws",
							ContentMarkdown: `Newton's Second Law in vector form:
$$\sum \vec{F} = m \vec{a}$$

### Friction Forces:
* Static Friction: $F_s \le \mu_s R$
* Limiting Equilibrium: $F_{\text{limit}} = \mu_s R$
* Kinetic Friction: $F_k = \mu_k R \quad (\mu_k < \mu_s)$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Friction & Pulley Mechanics Worked Problems",
							FileURL:  "https://cdn.learnsteer.lk/resources/mechanics-friction.pdf",
							FileType: "PDF",
							FileSize: "2.8 MB",
							Color:    "from-amber-500 to-orange-600",
						},
					},
				},
				{
					Number:      3,
					Title:       "Lesson 3: Work, Energy & Conservation of Linear Momentum",
					Instructor:  "Eng. K. Wickramasinghe",
					VideoURL:    "https://www.youtube.com/embed/URUJD5NEXC8",
					DurationMin: 52,
					LessonType:  "Worked Examples",
					IsLocked:    true,
				},
			},
		},
		{
			Number:      3,
			Name:        "Oscillations & Waves",
			Description: "Simple Harmonic Motion, Doppler effect, and Wave Optics",
			Color:       "#d97706",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Simple Harmonic Motion (SHM) Dynamics",
					Instructor:  "Eng. K. Wickramasinghe",
					VideoURL:    "https://www.youtube.com/embed/URUJD5NEXC8",
					DurationMin: 38,
					LessonType:  "Derivations",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Defining Differential Equation of SHM",
							ContentMarkdown: `$$\frac{d^2x}{dt^2} = -\omega^2 x$$
Where:
* Acceleration is directly proportional to displacement from equilibrium position and directed towards equilibrium.
* Period of oscillation: $T = \frac{2\pi}{\omega}$
* Simple Pendulum: $T = 2\pi \sqrt{\frac{L}{g}}$
* Mass-Spring system: $T = 2\pi \sqrt{\frac{m}{k}}$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "SHM Formula & Velocity-Displacement Graphs",
							FileURL:  "https://cdn.learnsteer.lk/resources/shm-summary.pdf",
							FileType: "PDF",
							FileSize: "1.7 MB",
							Color:    "from-yellow-500 to-amber-600",
						},
					},
				},
			},
		},
	}

	// 3. Chemistry Curriculum
	chemUnits := []unitSeed{
		{
			Number:      1,
			Name:        "Atomic Structure & Periodicity",
			Description: "Quantum mechanical atomic models, electronic configurations, and periodic trends",
			Color:       "#7C3AED",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Subatomic Particles, Isotopes & Electromagnetic Spectrum",
					Instructor:  "Prof. R. Jayawardena",
					VideoURL:    "https://www.youtube.com/embed/8IlzbrhLQ6A",
					DurationMin: 26,
					LessonType:  "Video & Summary",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Photon Energy and de Broglie Wavelength",
							ContentMarkdown: `$$E = h\nu = \frac{hc}{\lambda}$$
Where:
* $h = 6.626 \times 10^{-34}\text{ J s}$ (Planck's constant)
* $c = 3.0 \times 10^8\text{ m s}^{-1}$ (Speed of light)
* $\lambda = \frac{h}{p} = \frac{h}{mv}$ (de Broglie matter wavelength)`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Atomic Spectrum & Electronic Transition Guide",
							FileURL:  "https://cdn.learnsteer.lk/resources/chem-atomic-spectrum.pdf",
							FileType: "PDF",
							FileSize: "2.3 MB",
							Color:    "from-purple-500 to-indigo-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Quantum Numbers, Aufbau Principle & Periodic Trends",
					Instructor:  "Prof. R. Jayawardena",
					VideoURL:    "https://www.youtube.com/embed/8IlzbrhLQ6A",
					DurationMin: 38,
					LessonType:  "Chart Analysis",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Trends in Successive Ionization Energies ($IE_n$)",
							ContentMarkdown: `Successive ionization energies always increase ($IE_1 < IE_2 < IE_3 < \dots$).
A dramatic **steep jump** occurs when removing an electron from an inner noble gas core shell, indicating the group valence electron count!`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Periodic Table Trends Master Summary",
							FileURL:  "https://cdn.learnsteer.lk/resources/periodic-trends.pdf",
							FileType: "PDF",
							FileSize: "3.5 MB",
							Color:    "from-violet-500 to-purple-600",
						},
					},
				},
			},
		},
		{
			Number:      2,
			Name:        "Structure & Bonding",
			Description: "VSEPR molecular shapes, hybridization, and intermolecular forces",
			Color:       "#6D28D9",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: VSEPR Theory & Molecular Geometry",
					Instructor:  "Prof. R. Jayawardena",
					VideoURL:    "https://www.youtube.com/embed/8IlzbrhLQ6A",
					DurationMin: 44,
					LessonType:  "3D Visualization",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Electron Pair Repulsion Hierarchy",
							ContentMarkdown: `Repulsion strength:
$$\text{Lone Pair -- Lone Pair} > \text{Lone Pair -- Bond Pair} > \text{Bond Pair -- Bond Pair}$$

Common Geometries:
* $AX_2$: Linear ($180^\circ$)
* $AX_3$: Trigonal planar ($120^\circ$)
* $AX_4$: Tetrahedral ($109.5^\circ$)
* $AX_3E$: Trigonal pyramidal ($107^\circ$, e.g. $\text{NH}_3$)
* $AX_2E_2$: Bent / V-shaped ($104.5^\circ$, e.g. $\text{H}_2\text{O}$)`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "VSEPR Molecular Shapes Reference Pack",
							FileURL:  "https://cdn.learnsteer.lk/resources/vsepr-shapes.pdf",
							FileType: "PDF",
							FileSize: "2.9 MB",
							Color:    "from-indigo-500 to-purple-600",
						},
					},
				},
			},
		},
	}

	// 4. Combined Mathematics Curriculum
	mathsUnits := []unitSeed{
		{
			Number:      1,
			Name:        "Real Numbers & Polynomials",
			Description: "Quadratic equations, remainder theorem, and mathematical induction",
			Color:       "#3B82F6",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Quadratic Equations, Roots & Discriminant Analysis",
					Instructor:  "Chathura Gamage",
					VideoURL:    "https://www.youtube.com/embed/2BqOsqM5Vb8",
					DurationMin: 35,
					LessonType:  "Theory & Practice",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Roots and Coefficients Relations",
							ContentMarkdown: `For the quadratic $ax^2 + bx + c = 0 \quad (a \ne 0)$ with roots $\alpha, \beta$:
$$\alpha + \beta = -\frac{b}{a}$$
$$\alpha \beta = \frac{c}{a}$$

### Nature of Roots via Discriminant $\Delta = b^2 - 4ac$:
* $\Delta > 0$: Real and distinct roots
* $\Delta = 0$: Real and equal roots (repeated)
* $\Delta < 0$: Complex conjugate roots (no real roots)`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Quadratic Equations 100 Past Questions Pack",
							FileURL:  "https://cdn.learnsteer.lk/resources/quadratics-past-papers.pdf",
							FileType: "PDF",
							FileSize: "3.8 MB",
							Color:    "from-blue-500 to-indigo-600",
						},
					},
				},
				{
					Number:      2,
					Title:       "Lesson 2: Polynomials & Remainder / Factor Theorems",
					Instructor:  "Chathura Gamage",
					VideoURL:    "https://www.youtube.com/embed/2BqOsqM5Vb8",
					DurationMin: 42,
					LessonType:  "Step-by-Step",
					IsLocked:    false,
				},
			},
		},
		{
			Number:      2,
			Name:        "Coordinate Geometry & Straight Lines",
			Description: "Cartesian geometry, angles between lines, and perpendicular distance",
			Color:       "#1D4ED8",
			Lessons: []lessonSeed{
				{
					Number:      1,
					Title:       "Lesson 1: Gradient, Locus & Perpendicular Distance",
					Instructor:  "Chathura Gamage",
					VideoURL:    "https://www.youtube.com/embed/2BqOsqM5Vb8",
					DurationMin: 45,
					LessonType:  "Worked Examples",
					IsLocked:    false,
					Notes: []lessonNoteSeed{
						{
							SectionType: "text",
							Title:       "Perpendicular Distance Formula",
							ContentMarkdown: `Perpendicular distance $d$ from point $(x_1, y_1)$ to line $ax + by + c = 0$:
$$d = \frac{|a x_1 + b y_1 + c|}{\sqrt{a^2 + b^2}}$$

Angle $\theta$ between lines of gradients $m_1, m_2$:
$$\tan \theta = \left|\frac{m_1 - m_2}{1 + m_1 m_2}\right|$$`,
						},
					},
					Resources: []lessonResourceSeed{
						{
							Title:    "Coordinate Geometry Formula Guide & Diagram Sheet",
							FileURL:  "https://cdn.learnsteer.lk/resources/straight-lines-summary.pdf",
							FileType: "PDF",
							FileSize: "2.2 MB",
							Color:    "from-sky-500 to-blue-600",
						},
					},
				},
			},
		},
	}

	// Map curricula to matching subjects in DB
	curriculumMap := map[string][]unitSeed{
		"Biology":              bioUnits,
		"Physics":              phyUnits,
		"Chemistry":            chemUnits,
		"Combined Mathematics": mathsUnits,
	}

	for _, sub := range subjects {
		unitsToSeed, exists := curriculumMap[sub.Name]
		if !exists {
			continue
		}

		log.Printf("📦 Populating curriculum for Subject: %s (ID: %d, Stream: %s, Medium: %s)", sub.Name, sub.ID, sub.Stream, sub.Medium)
		for _, uSeed := range unitsToSeed {
			// Find or create Unit
			var unit lesson.Unit
			err := db.Where("subject_id = ? AND unit_number = ?", sub.ID, uSeed.Number).First(&unit).Error
			if err != nil {
				unit = lesson.Unit{
					SubjectID:   sub.ID,
					UnitNumber:  uSeed.Number,
					Name:        uSeed.Name,
					Description: uSeed.Description,
					Color:       uSeed.Color,
					OrderIndex:  uSeed.Number,
				}
				if err := db.Create(&unit).Error; err != nil {
					log.Printf("⚠️ Failed to create unit %s for subject %d: %v", uSeed.Name, sub.ID, err)
					continue
				}
				log.Printf("  📂 Created Unit %d: %s (ID: %d)", unit.UnitNumber, unit.Name, unit.ID)
			} else {
				// Update info
				unit.Name = uSeed.Name
				unit.Description = uSeed.Description
				unit.Color = uSeed.Color
				db.Save(&unit)
			}

			// Lessons in Unit
			for _, lSeed := range uSeed.Lessons {
				var les lesson.Lesson
				err := db.Where("unit_id = ? AND lesson_number = ?", unit.ID, lSeed.Number).First(&les).Error
				if err != nil {
					les = lesson.Lesson{
						UnitID:       unit.ID,
						LessonNumber: lSeed.Number,
						Title:        lSeed.Title,
						Instructor:   lSeed.Instructor,
						VideoURL:     lSeed.VideoURL,
						DurationMin:  lSeed.DurationMin,
						LessonType:   lSeed.LessonType,
						IsVisible:    true,
						IsLocked:     lSeed.IsLocked,
						OrderIndex:   lSeed.Number,
					}
					if err := db.Create(&les).Error; err != nil {
						log.Printf("⚠️ Failed to create lesson %s: %v", lSeed.Title, err)
						continue
					}
					log.Printf("    🎬 Created Lesson %d: %s (ID: %d)", les.LessonNumber, les.Title, les.ID)
				} else {
					les.Title = lSeed.Title
					les.Instructor = lSeed.Instructor
					les.VideoURL = lSeed.VideoURL
					les.DurationMin = lSeed.DurationMin
					les.LessonType = lSeed.LessonType
					les.IsVisible = true
					les.IsLocked = lSeed.IsLocked
					db.Save(&les)
				}

				// Lesson Notes
				for idx, nSeed := range lSeed.Notes {
					var note lesson.LessonNote
					err := db.Where("lesson_id = ? AND title = ?", les.ID, nSeed.Title).First(&note).Error
					if err != nil {
						note = lesson.LessonNote{
							LessonID:        les.ID,
							SectionType:     nSeed.SectionType,
							Title:           nSeed.Title,
							ContentMarkdown: nSeed.ContentMarkdown,
							ImageURL:        nSeed.ImageURL,
							OrderIndex:      idx + 1,
						}
						db.Create(&note)
					} else {
						note.SectionType = nSeed.SectionType
						note.ContentMarkdown = nSeed.ContentMarkdown
						db.Save(&note)
					}
				}

				// Lesson Resources
				for _, rSeed := range lSeed.Resources {
					var res lesson.LessonResource
					err := db.Where("lesson_id = ? AND title = ?", les.ID, rSeed.Title).First(&res).Error
					if err != nil {
						res = lesson.LessonResource{
							LessonID: les.ID,
							Title:    rSeed.Title,
							FileURL:  rSeed.FileURL,
							FileType: rSeed.FileType,
							FileSize: rSeed.FileSize,
							Color:    rSeed.Color,
						}
						db.Create(&res)
					} else {
						res.FileURL = rSeed.FileURL
						res.FileSize = rSeed.FileSize
						res.FileType = rSeed.FileType
						res.Color = rSeed.Color
						db.Save(&res)
					}
				}
			}
		}
	}
}

// -------------------------------------------------------------
// Revision Modules
// -------------------------------------------------------------
func seedRevisionModules(db *gorm.DB, subjects map[string]lesson.Subject) {
	for _, sub := range subjects {
		modules := []lesson.RevisionModule{
			{
				SubjectID:        sub.ID,
				Title:            fmt.Sprintf("%s Rapid Revision: High-Yield Short Notes", sub.Name),
				TopicsCount:      14,
				ShortNotesPdfURL: fmt.Sprintf("https://cdn.learnsteer.lk/revision/%s-short-notes.pdf", sub.Code),
				EssayGuidePdfURL: fmt.Sprintf("https://cdn.learnsteer.lk/revision/%s-essay-guide.pdf", sub.Code),
				IsPopular:        true,
			},
			{
				SubjectID:        sub.ID,
				Title:            fmt.Sprintf("%s Essay Masterclass: Common Examiner Traps", sub.Name),
				TopicsCount:      10,
				ShortNotesPdfURL: fmt.Sprintf("https://cdn.learnsteer.lk/revision/%s-essay-masterclass.pdf", sub.Code),
				EssayGuidePdfURL: fmt.Sprintf("https://cdn.learnsteer.lk/revision/%s-marking-tips.pdf", sub.Code),
				IsPopular:        true,
			},
			{
				SubjectID:        sub.ID,
				Title:            fmt.Sprintf("%s 10-Year Past Paper Thematic Review", sub.Name),
				TopicsCount:      18,
				ShortNotesPdfURL: fmt.Sprintf("https://cdn.learnsteer.lk/revision/%s-thematic-past-papers.pdf", sub.Code),
				EssayGuidePdfURL: fmt.Sprintf("https://cdn.learnsteer.lk/revision/%s-model-solutions.pdf", sub.Code),
				IsPopular:        false,
			},
		}

		for _, m := range modules {
			var existing lesson.RevisionModule
			if err := db.Where("subject_id = ? AND title = ?", sub.ID, m.Title).First(&existing).Error; err != nil {
				db.Create(&m)
			}
		}
	}
	log.Println("✅ Revision Modules seeded.")
}

// -------------------------------------------------------------
// Past Papers
// -------------------------------------------------------------
func seedPastPapers(db *gorm.DB, subjects map[string]lesson.Subject) {
	for _, sub := range subjects {
		papers := []lesson.PastPaper{
			{
				SubjectID:        sub.ID,
				Year:             2023,
				Badge:            "A/L PAST PAPER",
				IsModel:          false,
				Title:            fmt.Sprintf("G.C.E. A/L Examination 2023 — %s", sub.Name),
				DurationMin:      180,
				Structure:        "MCQ & Structured Essay",
				PaperPdfURL:      fmt.Sprintf("https://cdn.learnsteer.lk/papers/%s-2023.pdf", sub.Code),
				MarkingSchemeURL: fmt.Sprintf("https://cdn.learnsteer.lk/marking/%s-2023-ms.pdf", sub.Code),
			},
			{
				SubjectID:        sub.ID,
				Year:             2022,
				Badge:            "A/L PAST PAPER",
				IsModel:          false,
				Title:            fmt.Sprintf("G.C.E. A/L Examination 2022 — %s", sub.Name),
				DurationMin:      180,
				Structure:        "MCQ & Structured Essay",
				PaperPdfURL:      fmt.Sprintf("https://cdn.learnsteer.lk/papers/%s-2022.pdf", sub.Code),
				MarkingSchemeURL: fmt.Sprintf("https://cdn.learnsteer.lk/marking/%s-2022-ms.pdf", sub.Code),
			},
			{
				SubjectID:        sub.ID,
				Year:             2021,
				Badge:            "A/L PAST PAPER",
				IsModel:          false,
				Title:            fmt.Sprintf("G.C.E. A/L Examination 2021 — %s", sub.Name),
				DurationMin:      180,
				Structure:        "MCQ & Structured Essay",
				PaperPdfURL:      fmt.Sprintf("https://cdn.learnsteer.lk/papers/%s-2021.pdf", sub.Code),
				MarkingSchemeURL: fmt.Sprintf("https://cdn.learnsteer.lk/marking/%s-2021-ms.pdf", sub.Code),
			},
			{
				SubjectID:        sub.ID,
				Year:             2024,
				Badge:            "PROVINCIAL MODEL PAPER",
				IsModel:          true,
				Title:            fmt.Sprintf("Western Province Model Paper 2024 — %s", sub.Name),
				DurationMin:      180,
				Structure:        "Full 50 MCQ & 4 Essay Questions",
				PaperPdfURL:      fmt.Sprintf("https://cdn.learnsteer.lk/papers/%s-wp-2024.pdf", sub.Code),
				MarkingSchemeURL: fmt.Sprintf("https://cdn.learnsteer.lk/marking/%s-wp-2024-ms.pdf", sub.Code),
			},
		}

		for _, p := range papers {
			var existing lesson.PastPaper
			if err := db.Where("subject_id = ? AND year = ? AND is_model = ?", sub.ID, p.Year, p.IsModel).First(&existing).Error; err != nil {
				db.Create(&p)
			}
		}
	}
	log.Println("✅ Past Papers seeded.")
}

// -------------------------------------------------------------
// Student Progress and Q&A Threads
// -------------------------------------------------------------
func seedProgressAndQA(db *gorm.DB) {
	// 1. Get sample users
	type UserMini struct {
		ID        uint
		StudentID string
		Nickname  string
		FirstName string
		LastName  string
	}
	var users []UserMini
	db.Table("users").Select("id, student_id, nickname, first_name, last_name").Limit(10).Find(&users)
	if len(users) == 0 {
		log.Println("⚠️ No users found in database, skipping progress and Q&A seeds.")
		return
	}

	// 2. Fetch all seeded lessons
	var lessons []lesson.Lesson
	db.Order("id asc").Find(&lessons)
	if len(lessons) == 0 {
		return
	}

	// 3. Seed Realistic Q&A for the first 5 lessons
	sampleQAs := []struct {
		Question       string
		Answer         string
		InstructorName string
		Likes          int
	}{
		{
			Question:       "Why is the resolving power of an electron microscope much higher than that of a light microscope?",
			Answer:         "The resolving limit is directly constrained by the wavelength of radiation used (Resolution ~ lambda / 2). Accelerated electrons have a de Broglie wavelength (approx 0.005 nm) hundreds of thousands of times shorter than visible light photons (400-700 nm), allowing electron microscopes to resolve sub-nanometer details.",
			InstructorName: "Dr. S. Perera",
			Likes:          19,
		},
		{
			Question:       "In the fluid mosaic model, what exactly prevents the membrane from freezing at low temperatures?",
			Answer:         "Cholesterol molecules intercalate between phospholipid fatty acid tails, disrupting their regular packing and preventing tight crystallization into a gel state. Additionally, kinks in cis-unsaturated fatty acid tails maintain fluid volume.",
			InstructorName: "Dr. S. Perera",
			Likes:          15,
		},
		{
			Question:       "What is the key diagnostic difference between Metaphase and Anaphase under high power light microscope?",
			Answer:         "At Metaphase, chromosomes are aligned along the central equatorial plate with sister chromatids still joined at centromeres. At Anaphase, centromeres have cleaved, and V-shaped daughter chromosomes are migrating toward opposite spindle poles.",
			InstructorName: "Dr. S. Perera",
			Likes:          24,
		},
		{
			Question:       "Can a physical quantity have units but no dimensions?",
			Answer:         "Yes! Supplementary physical angles (radian for plane angle, steradian for solid angle) have SI units (rad, sr) but are mathematically defined as arc length / radius ([L]/[L] = 1), making them completely dimensionless.",
			InstructorName: "Eng. K. Wickramasinghe",
			Likes:          28,
		},
		{
			Question:       "Why is standard electrode potential of the standard hydrogen electrode (SHE) defined as exactly 0.00 V?",
			Answer:         "Because single absolute half-cell electrode potentials cannot be measured experimentally in isolation (any voltmeter requires a closed circuit with two electrodes). By universal IUPAC convention, the SHE was chosen as the arbitrary zero reference baseline against which all other redox couples are compared at 298 K, 1 atm, and 1 mol/dm³ H+.",
			InstructorName: "Prof. R. Jayawardena",
			Likes:          31,
		},
	}

	for i, q := range sampleQAs {
		lessonIdx := i % len(lessons)
		targetLesson := lessons[lessonIdx]
		user := users[i%len(users)]

		var existing lesson.LessonQA
		err := db.Where("lesson_id = ? AND question = ?", targetLesson.ID, q.Question).First(&existing).Error
		if err != nil {
			displayName := user.Nickname
			avatar := "ST"
			if len(user.Nickname) >= 2 {
				avatar = string([]rune(user.Nickname)[:2])
			}

			newQA := lesson.LessonQA{
				LessonID:       targetLesson.ID,
				UserID:         user.ID,
				UserName:       displayName,
				UserAvatar:     avatar,
				Question:       q.Question,
				Answer:         q.Answer,
				InstructorName: q.InstructorName,
				IsAnswered:     true,
				Likes:          q.Likes,
				IsVisible:      true,
			}
			db.Create(&newQA)
		}
	}
	log.Println("✅ Q&A threads seeded.")

	// 4. Seed user lesson progress for first 3 students so dashboards and progress bars look lively!
	now := time.Now()
	for _, u := range users[:3] {
		for j, les := range lessons[:min(6, len(lessons))] {
			var prog lesson.UserLessonProgress
			err := db.Where("user_id = ? AND lesson_id = ?", u.ID, les.ID).First(&prog).Error
			isCompleted := j < 3
			percent := 100
			if !isCompleted {
				percent = 45 * (j % 2)
			}

			if err != nil {
				prog = lesson.UserLessonProgress{
					UserID:          u.ID,
					LessonID:        les.ID,
					IsCompleted:     isCompleted,
					ProgressPercent: percent,
					CompletedAt:     &now,
					LastWatchedAt:   now,
				}
				db.Create(&prog)
			} else {
				prog.IsCompleted = isCompleted
				prog.ProgressPercent = percent
				prog.LastWatchedAt = now
				db.Save(&prog)
			}
		}
	}
	log.Println("✅ User Lesson Progress seeded.")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
